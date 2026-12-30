package upload

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"mime"
	"mime/multipart"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

const (
	maxFormTexts   = 1000
	maxFieldFiles  = 1000     // for a field without MaxEntries
	maxFormText    = 42 << 20 // for an app without a limit for its messages, as net/http
	maxPartHeader  = 16 << 10
	maxHeaderLines = 16
	maxFileName    = 1 << 10 // no file system has a longer one

	firstStep = 4 << 10
	readStep  = 64 << 10
	readWait  = 30 * time.Second // for each readStep
)

// ErrFormTooLarge refuses a form with too much text, too many texts or too long headers.
var ErrFormTooLarge = errors.New("the form has too much text or too many fields")

// errStartMissing refuses a form that is not whole, because a middleware read a part of
// it. For example, net/http gives FormValue no error for a form with too many fields.
var errStartMissing = errors.New("the start of the form is missing. A middleware read it")

// RequestReader reads the forms with files of one handler. It writes each file one time,
// and never holds one in memory.
type RequestReader struct {
	MaxText int64 // for the names and the texts of one form together

	wait   time.Duration // in place of readWait, for tests
	warned sync.Once
}

// FormTarget says where the files of one form go.
type FormTarget struct {
	Config func(field string) (uploadtypes.UploadConfig, bool)
	// Folder is for the files of a field without UploadConfig.Dir. The caller removes it,
	// also after an error of Read.
	Folder string
	// Stream takes a file of a Proxied field while it arrives. before has the texts and
	// the files that came before this file.
	Stream func(file FormFile, content io.Reader, before *Form) error
}

// Form is a form that arrived whole. Its files have the sequence of the request.
type Form struct {
	Texts map[string][]string
	Files []FormFile
}

// FormFile is a file and the field that it belongs to.
type FormFile struct {
	Field string
	*uploadtypes.UploadEntry
	path string // the file that core made. The app can change TempPath to a file of its own
}

// Discard removes all files of the form, also those in UploadConfig.Dir. If the app
// cleared TempPath, it keeps the file.
func (f *Form) Discard() {
	for _, file := range f.Files {
		file.remove()
	}
}

func (file FormFile) remove() {
	if file.path == "" || file.TempPath == "" {
		return
	}
	if err := os.Remove(file.path); err != nil && !os.IsNotExist(err) {
		slog.Warn("Failed to remove upload file",
			slog.String("component", "upload_handler"),
			slog.String("path", file.path),
			slog.Any("error", err))
	}
}

// Read reads a form. With an error, no file of it stays, and no action must run:
//   - a *ValidationError has the field of a refused file
//   - an error of Stream comes back as it is
//   - ErrFormTooLarge
//   - each other error: the form is not whole, or the server cannot write a file
//
// After a form without an error, the answer has no write limit, because the action can
// need longer than it. Call LimitAnswer just before the answer.
//
// If middleware read the form before, its undeclared files belong to the app. The files
// then have the sequence of the names of their fields.
func (rr *RequestReader) Read(w http.ResponseWriter, r *http.Request, to FormTarget) (*Form, error) {
	form := &Form{Texts: make(map[string][]string)}
	whole := false
	defer func() { // also after a panic of the app
		if !whole {
			form.Discard()
			LimitAnswer(w, r)
		}
	}()

	body := rr.newTimedBody(w, r)
	defer body.stop()

	f := &formReader{FormTarget: to, form: form, count: make(map[string]int), room: maxFormText, step: readStep}
	if rr.MaxText > 0 {
		f.room = min(rr.MaxText, math.MaxInt64-1) // readPart adds 1
	}
	if r.ContentLength >= 0 { // no larger buffers than the form needs
		f.step = int(min(max(r.ContentLength, 4<<10), readStep))
	}
	var err error
	if r.MultipartForm != nil {
		body.ended = true
		err = f.readParsed(r)
	} else {
		err = f.readBody(r, body)
	}
	if err != nil {
		return nil, err
	}
	whole = true
	return form, nil
}

// LimitAnswer gives the answer the write limit of the server, from now on. So a browser
// that does not read cannot hold the connection.
func LimitAnswer(w http.ResponseWriter, r *http.Request) {
	if server := serverOf(r); server != nil && server.WriteTimeout > 0 {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(server.WriteTimeout))
	}
}

func serverOf(r *http.Request) *http.Server {
	server, _ := r.Context().Value(http.ServerContextKey).(*http.Server)
	return server
}

type formReader struct {
	FormTarget
	form  *Form
	texts int
	room  int64          // bytes of text that can still come
	count map[string]int // files of each field
	step  int            // the largest size of a buffer
	buf   []byte         // of a file
}

func (f *formReader) readBody(r *http.Request, body *timedBody) error {
	start, err := readStart(r, body)
	if err != nil {
		return err
	}
	content := &stepReader{Reader: io.MultiReader(start, body), most: f.step}
	// Without the end of the form, "\r\n" does not make a whole one.
	meter := &meter{Reader: io.MultiReader(content, strings.NewReader("\r\n"), cutShort{})}
	original := r.Body
	r.Body = io.NopCloser(meter)
	parts, err := r.MultipartReader()
	r.Body = original
	if err != nil {
		return err
	}
	for {
		meter.left = maxPartHeader
		part, err := parts.NextRawPart()
		if err == io.EOF {
			// Only at the end of the body can net/http see that a browser goes away.
			meter.left = maxPartHeader
			_, _ = io.Copy(io.Discard, meter)
			if body.ended && body.total < r.ContentLength {
				return errStartMissing
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("failed to read the form: %w", err)
		}
		meter.left = math.MaxInt64
		if err := f.readPart(part); err != nil {
			return err
		}
	}
}

// readStart returns the first bytes of a body without a length. If they do not start a
// form, a part of it is missing. With a length, readBody counts the bytes at the end.
func readStart(r *http.Request, body io.Reader) (io.Reader, error) {
	if r.ContentLength >= 0 {
		return strings.NewReader(""), nil
	}
	_, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	boundary := []byte("--" + params["boundary"])
	start := make([]byte, len("\r\n")+len(boundary))
	n, err := io.ReadFull(body, start)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, fmt.Errorf("failed to read the form: %w", err)
	}
	if !bytes.HasPrefix(bytes.TrimPrefix(start[:n], []byte("\r\n")), boundary) {
		return nil, errStartMissing
	}
	return bytes.NewReader(start[:n]), nil
}

func (f *formReader) readPart(part *multipart.Part) error {
	field, name, isFile, err := readPartHeader(part)
	if err != nil {
		return fmt.Errorf("failed to read the header of a form field: %w", err)
	}
	if field == "" {
		return f.countText() // net/http skips it too
	}
	if isFile {
		return f.readFile(field, name, part.Header.Get("Content-Type"), -1, part)
	}
	text, err := io.ReadAll(io.LimitReader(part, f.room+1))
	if err != nil {
		return fmt.Errorf("failed to read the form field %q: %w", field, err)
	}
	return f.addText(field, string(text))
}

// readPartHeader refuses a header that has much more than the names, because its lines
// and parameters take more processor time than content. No browser sends one.
//
// The names are the ones that net/http gives. Its rules change with the version of Go, and
// they are not the rules of mime.ParseMediaType.
func readPartHeader(part *multipart.Part) (field, name string, isFile bool, err error) {
	header, lines := part.Header, 0
	for _, values := range header {
		lines += len(values)
	}
	if lines > maxHeaderLines {
		return "", "", false, ErrFormTooLarge
	}
	if strings.EqualFold(header.Get("Content-Transfer-Encoding"), "quoted-printable") {
		return "", "", false, errors.New("core does not decode quoted-printable")
	}
	disposition := header.Get("Content-Disposition")
	kind, params, err := mime.ParseMediaType(disposition)
	if err != nil {
		return "", "", false, err
	}
	if kind != "form-data" {
		return "", "", false, fmt.Errorf("%q is not form-data", kind)
	}
	path, isFile := params["filename"]
	field, name = part.FormName(), part.FileName()
	// One byte of a name needs at most 3 in filename*=, and 1 in filename=.
	if len(disposition) > 4*(len(params["name"])+len(path))+256 {
		return "", "", false, ErrFormTooLarge
	}
	// With an empty name, it is an input without a file.
	return field, name, name != "" || isFile && path == "", nil
}

func (f *formReader) addText(name, text string) error {
	f.room -= int64(len(name) + len(text))
	if err := f.countText(); err != nil {
		return err
	}
	f.form.Texts[name] = append(f.form.Texts[name], text)
	return nil
}

func (f *formReader) countText() error {
	if f.texts++; f.texts > maxFormTexts || f.room < 0 {
		return ErrFormTooLarge
	}
	return nil
}

// readParsed takes a form that middleware read.
func (f *formReader) readParsed(r *http.Request) error {
	if err := r.ParseMultipartForm(0); err != nil { // the middleware used MultipartReader
		return err
	}
	for name, texts := range r.MultipartForm.Value {
		_, isUpload := f.Config(name)
		for _, text := range texts {
			if isUpload && text == "" {
				continue // net/http makes a text of an input without a file
			}
			if err := f.addText(name, text); err != nil {
				return err
			}
		}
	}
	for _, field := range slices.Sorted(maps.Keys(r.MultipartForm.File)) {
		if _, declared := f.Config(field); !declared {
			continue
		}
		for _, header := range r.MultipartForm.File[field] {
			if err := f.readParsedFile(field, header); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *formReader) readParsedFile(field string, header *multipart.FileHeader) error {
	content, err := header.Open()
	if err != nil {
		return fmt.Errorf("failed to open an uploaded file: %w", err)
	}
	defer func() { _ = content.Close() }()
	return f.readFile(field, header.Filename, header.Header.Get("Content-Type"), header.Size, content)
}

// readFile takes one file. The size is -1 if it is not known before.
func (f *formReader) readFile(field, name, clientType string, size int64, r io.Reader) error {
	content := &fileContent{Reader: r}
	if name == "" {
		n, err := content.Read(make([]byte, 1))
		switch {
		case n > 0:
			return &ValidationError{Field: field, Message: "the file has no name"}
		case err != io.EOF:
			return fmt.Errorf("failed to read the form: %w", err)
		}
		return f.countText() // an input without a file
	}
	config, declared := f.Config(field)
	if !declared {
		slog.Warn("Refused a file: no WithUpload declares its field",
			slog.String("component", "upload_handler"),
			slog.String("upload_name", field))
		return &ValidationError{Field: field, Message: fmt.Sprintf("upload %q not configured", field)}
	}
	id, err := GenerateEntryID()
	if err != nil {
		return err
	}
	file := FormFile{Field: field, UploadEntry: &uploadtypes.UploadEntry{
		ID:         id,
		ClientName: filepath.Base(name),
		ClientType: clientType,
		ClientSize: size,
	}}
	if err := f.check(file, config); err != nil {
		return err
	}

	content.max = config.MaxFileSize
	defer func() {
		if !file.Done {
			file.remove()
		}
	}()
	if err := f.take(&file, config, content); err != nil {
		return err
	}
	file.ClientSize = content.n
	file.Valid, file.Done, file.Progress = true, true, 100
	f.form.Files = append(f.form.Files, file)
	return nil
}

// check refuses a file before its content.
func (f *formReader) check(file FormFile, config uploadtypes.UploadConfig) error {
	if config.MaxEntries <= 0 {
		config.MaxEntries = maxFieldFiles
	}
	f.count[file.Field]++
	err := ValidateCount(f.count[file.Field], config)
	if err == nil {
		err = ValidateEntry(file.UploadEntry, config)
	}
	if refused, ok := err.(*ValidationError); ok {
		refused.Field = file.Field
		return refused
	}
	if err == nil && !isFileName(file.ClientName) {
		return &ValidationError{Field: file.Field, Message: "the file name is not valid"}
	}
	return err
}

// isFileName reports whether an app can use the result of filepath.Base as a name.
func isFileName(name string) bool {
	return name != "." && name != ".." && name != string(filepath.Separator) &&
		!strings.ContainsRune(name, 0) && len(name) <= maxFileName
}

// take brings the content to its place. The error of the content comes first, because
// the app can lose it.
func (f *formReader) take(file *FormFile, config uploadtypes.UploadConfig, content *fileContent) error {
	var err error
	switch config.Mode {
	case uploadtypes.UploadModeProxied:
		err = f.stream(*file, content)
	case uploadtypes.UploadModePreview:
		file.Preview = true
		_, _ = io.Copy(io.Discard, content)
	default: // also a Direct field: without JavaScript, the file comes here
		err = f.store(file, config.Dir, content)
	}

	tooLarge := content.err == uploadtypes.ErrUploadTooLarge
	switch {
	case content.err != nil && content.err != io.EOF && !tooLarge:
		return fmt.Errorf("failed to read an uploaded file: %w", content.err)
	case errors.Is(err, uploadtypes.ErrUploadTooLarge), err == nil && tooLarge:
		return &ValidationError{Field: file.Field, Message: fmt.Sprintf("file exceeds maximum size of %d bytes", config.MaxFileSize)}
	case err == nil && content.n == 0:
		return &ValidationError{Field: file.Field, Message: "the file is empty"}
	}
	return err
}

// stream gives the file to the app, but not an empty one.
func (f *formReader) stream(file FormFile, content *fileContent) error {
	first := make([]byte, 512) // so much http.DetectContentType reads
	n, _ := content.Read(first)
	if n == 0 {
		return nil
	}
	content.first = first[:n]
	if err := f.Stream(file, content, f.form); err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, content) // what the app did not read
	return nil
}

// store writes the file below dir, or below the folder of the form.
func (f *formReader) store(file *FormFile, dir string, content *fileContent) (err error) {
	var dst *os.File
	defer func() {
		if dst != nil {
			err = errors.Join(err, dst.Close())
		}
	}()
	for content.err == nil {
		n := f.fill(content)
		if n == 0 || content.err != nil && content.err != io.EOF {
			break
		}
		if dst == nil {
			if dst, err = f.create(*file, dir); err != nil {
				return err
			}
			file.path, file.TempPath = dst.Name(), dst.Name()
		}
		if _, err := dst.Write(f.buf[:n]); err != nil {
			return fmt.Errorf("failed to write upload file: %w", err)
		}
	}
	return nil
}

// fill reads the next step of a file into buf. Only a file that needs it gets a larger buf.
func (f *formReader) fill(content io.Reader) (n int) {
	for {
		m, _ := io.ReadFull(content, f.buf[n:])
		if n += m; n < len(f.buf) || n == f.step {
			return n
		}
		f.buf = larger(f.buf, f.step)
	}
}

func (f *formReader) create(file FormFile, dir string) (*os.File, error) {
	folderMode, mode := os.FileMode(0o755), os.FileMode(0o600)
	if dir == "" {
		// An app can move this file to a folder that a different program reads.
		dir, folderMode, mode = f.Folder, 0o700, 0o666
	}
	if dir == "" {
		return nil, errors.New("there is no folder for uploads")
	}
	dir = filepath.Join(dir, file.Field)
	if err := os.MkdirAll(dir, folderMode); err != nil {
		return nil, fmt.Errorf("failed to create upload folder: %w", err)
	}
	dst, err := os.OpenFile(filepath.Join(dir, file.ID), os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return nil, fmt.Errorf("failed to create upload file: %w", err)
	}
	return dst, nil
}

// stepReader reads a body in steps. After a step that the sender filled, the next
// one is larger. So a request that waits holds little memory, and a fast one needs few calls.
type stepReader struct {
	io.Reader
	most int
	buf  []byte
	n    int    // bytes of the last step
	rest []byte // of them, the ones that Read did not give yet
	err  error
}

func (s *stepReader) Read(p []byte) (int, error) {
	if len(s.rest) == 0 && s.err == nil {
		if s.n == len(s.buf) && s.n < s.most {
			s.buf = larger(s.buf, s.most)
		}
		s.n, s.err = s.Reader.Read(s.buf)
		s.rest = s.buf[:s.n]
	}
	if len(s.rest) == 0 {
		return 0, s.err
	}
	n := copy(p, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

// larger returns a larger buffer that starts with the bytes of buf.
func larger(buf []byte, most int) []byte {
	next := make([]byte, min(max(4*len(buf), firstStep), most))
	copy(next, buf)
	return next
}

// fileContent is the content of one file. It gives at most max bytes, and it repeats
// its error, because the app can read on after one.
type fileContent struct {
	io.Reader
	max   int64 // 0 = no limit
	n     int64
	err   error
	first []byte // bytes that Read gives again
}

func (c *fileContent) Read(p []byte) (int, error) {
	if len(c.first) > 0 {
		n := copy(p, c.first)
		c.first = c.first[n:]
		return n, nil
	}
	if c.err != nil {
		return 0, c.err
	}
	left := c.max - c.n
	if c.max > 0 && int64(len(p)) > left {
		p = p[:left+1]
	}
	n, err := c.Reader.Read(p)
	if c.max > 0 && int64(n) > left {
		n, err = int(left), uploadtypes.ErrUploadTooLarge
	}
	c.n += int64(n)
	c.err = err
	return n, err
}

// meter limits what net/http reads and keeps before core sees it.
type meter struct {
	io.Reader
	left int64
}

func (m *meter) Read(p []byte) (int, error) {
	if m.left <= 0 {
		return 0, ErrFormTooLarge
	}
	n, err := m.Reader.Read(p[:min(int64(len(p)), m.left)])
	m.left -= int64(n)
	return n, err
}

type cutShort struct{}

func (cutShort) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// timedBody gives a browser readWait for each readStep. Only the time in which core
// waits for bytes counts, and not the time in which the app works. The write limit is
// off, because with HTTP/2 it ends the body.
type timedBody struct {
	io.Reader
	control *http.ResponseController // nil if core cannot move the limits
	wait    time.Duration
	left    time.Duration // for the rest of this step
	got     int           // bytes of this step
	total   int64
	ended   bool
}

func (rr *RequestReader) newTimedBody(w http.ResponseWriter, r *http.Request) *timedBody {
	b := &timedBody{Reader: r.Body, control: http.NewResponseController(w), wait: readWait}
	if rr.wait > 0 {
		b.wait = rr.wait
	}
	b.left = b.wait
	if errors.Is(b.control.SetWriteDeadline(time.Time{}), http.ErrNotSupported) {
		b.control = nil
		if serverOf(r) != nil {
			rr.warned.Do(func() {
				slog.Warn("A slow upload can fail, because core cannot move the time limits of the server. Add the method Unwrap() http.ResponseWriter to each ResponseWriter of your middleware",
					slog.String("component", "upload_handler"),
					slog.String("response_writer", fmt.Sprintf("%T", w)))
			})
		}
	}
	return b
}

func (b *timedBody) Read(p []byte) (int, error) {
	start := time.Now()
	b.setReadLimit(start.Add(b.left))
	n, err := b.Reader.Read(p)
	b.left -= time.Since(start)
	b.total += int64(n)
	if b.got += n; b.got >= readStep {
		b.got, b.left = b.got%readStep, b.wait
	}
	if err == nil && b.left <= 0 {
		err = os.ErrDeadlineExceeded
	}
	b.ended = err == io.EOF
	if err == nil || b.ended {
		b.setReadLimit(time.Time{})
	}
	return n, err
}

func (b *timedBody) setReadLimit(t time.Time) {
	if b.control != nil {
		_ = b.control.SetReadDeadline(t)
	}
}

// stop lets the read limit go on if a part of the body is still open, because net/http
// reads this part after the answer.
func (b *timedBody) stop() {
	if !b.ended && b.left > 0 {
		b.setReadLimit(time.Now().Add(b.left))
	}
}
