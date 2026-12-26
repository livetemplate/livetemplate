package upload

import (
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"

	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// maxEmptyProbeReads bounds how many consecutive (0, nil) reads the LimitGuard
// EOF probe tolerates before giving up, so a permanently-stalled reader can't
// spin forever (matches the spirit of io.Copy's no-progress guard).
const maxEmptyProbeReads = 100

// allPartsCap bounds the memory for one form without the content of its files: the values
// and the headers, which have the names of the fields and files. It is the limit of
// ParseMultipartForm(MaxMemory). Each part also costs partOverhead, so that many empty
// parts reach the limit too.
const (
	allPartsCap  = MaxMemory + 10<<20
	partOverhead = 200
)

func headerSize(part *multipart.Part) (size int) {
	for _, values := range part.Header {
		for _, v := range values {
			size += len(v)
		}
	}
	return size
}

// StreamMultipart iterates a multipart/form-data body via r.MultipartReader()
// WITHOUT calling ParseMultipartForm, so file bytes are never staged to disk by
// the stdlib. Non-file parts are buffered into the returned values map (so the
// caller can rebuild the action message). File parts are routed by
// isStreaming(field): streaming fields go to onFile (consumed inline as an
// io.Reader), all other file parts go to onStaged (may be nil).
//
// onFile/onStaged receive the live *multipart.Part. A callback that returns an
// error refuses its file. StreamMultipart returns the error verbatim as refused, so a
// *ValidationError from validation surfaces to the caller for per-field error mapping.
// It skips all later files, but it still reads the later values: the name of the
// action can come after the file.
//
// With err, the body did not arrive whole, so the caller must not run the action.
//
// onFile additionally receives the form values parsed *so far* — every non-file
// part that appeared before this file part in the body. Because parts stream in
// body order, a value is visible to onFile only if its input precedes the file
// input in the form (the caller exposes these to Controller.OnUpload, so a record
// id must be ordered ahead of the file input to be readable mid-stream).
func StreamMultipart(
	r *http.Request,
	isStreaming func(field string) bool,
	onFile func(part *multipart.Part, values map[string][]string) error,
	onStaged func(part *multipart.Part) error,
) (values map[string][]string, refused, err error) {
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read multipart body: %w", err)
	}

	values = make(map[string][]string)
	room := allPartsCap
	for {
		part, err := mr.NextPart()
		if err == io.EOF { // errors.Is is also true for a body that ends too early
			return values, refused, nil
		}
		if err != nil {
			return nil, nil, fmt.Errorf("failed to read multipart part: %w", err)
		}

		if room -= headerSize(part) + partOverhead; room < 0 {
			return nil, nil, multipart.ErrMessageTooLarge
		}

		// Value part (no filename): buffer it for action-message reconstruction.
		if part.FileName() == "" {
			name := part.FormName()
			b, readErr := io.ReadAll(io.LimitReader(part, int64(room)+1))
			if readErr != nil {
				return nil, nil, fmt.Errorf("failed to read form value %q: %w", name, readErr)
			}
			if room -= len(b); room < 0 {
				return nil, nil, multipart.ErrMessageTooLarge
			}
			values[name] = append(values[name], string(b))
			continue
		}

		if refused != nil {
			continue
		}
		if isStreaming(part.FormName()) {
			refused = onFile(part, values)
		} else if onStaged != nil {
			refused = onStaged(part)
		}
		// A non-streaming file part with no staged sink is intentionally dropped.
		// In practice this doesn't fire: Direct fields POST bytes straight to
		// cloud, and Preview files stay on-device, so neither appears here.
	}
}

// LimitGuard wraps a reader and enforces a maximum byte count mid-stream. It
// passes through at most max bytes; once the source is found to exceed max it
// returns uploadtypes.ErrUploadTooLarge (with zero bytes) instead of io.EOF, so
// a streaming copy to remote storage aborts WITHOUT first writing the oversize
// bytes — no truncated/partial object is committed. A max of 0 means unlimited.
type LimitGuard struct {
	r   io.Reader
	n   int64
	max int64
}

func (l *LimitGuard) Read(p []byte) (int, error) {
	if l.max <= 0 {
		n, err := l.r.Read(p)
		l.n += int64(n)
		return n, err
	}

	remaining := l.max - l.n
	if remaining <= 0 {
		// We've already delivered max bytes. Peek one more to tell "exactly max"
		// (EOF → success) from "more than max" (ErrUploadTooLarge) without ever
		// handing the oversize byte to the consumer. Tolerate a reader that
		// returns (0, nil) (allowed by io.Reader) — returning it would spin
		// io.Copy — but bound the retries so a permanently-stalled reader can't
		// loop forever; mirror io.Copy's own no-progress guard.
		var probe [1]byte
		for retries := 0; ; retries++ {
			m, err := l.r.Read(probe[:])
			if m > 0 {
				return 0, uploadtypes.ErrUploadTooLarge
			}
			if errors.Is(err, io.EOF) {
				return 0, io.EOF
			}
			if err != nil {
				return 0, err
			}
			if retries >= maxEmptyProbeReads {
				return 0, io.ErrNoProgress
			}
			// (0, nil): no data yet, not EOF — retry the probe.
		}
	}

	// Never read more than the remaining budget so the consumer sees ≤ max bytes.
	if int64(len(p)) > remaining {
		p = p[:remaining]
	}
	n, err := l.r.Read(p)
	l.n += int64(n)
	return n, err
}

// NewLimitGuard returns a reader over src that fails with
// uploadtypes.ErrUploadTooLarge once more than max bytes are read (max 0 =
// unlimited). It also reports the number of bytes read so far via Count.
func NewLimitGuard(src io.Reader, max int64) *LimitGuard {
	return &LimitGuard{r: src, max: max}
}

// Count returns the number of bytes read through the guard so far.
func (l *LimitGuard) Count() int64 { return l.n }

// ValidateFileHeader validates a streaming file part's Accept rule from its
// header alone (filename + Content-Type), before any bytes are read. The error has
// the name of the upload field. MaxFileSize is enforced separately mid-stream by
// LimitGuard, since the part carries no size under MultipartReader.
func ValidateFileHeader(part *multipart.Part, config uploadtypes.UploadConfig) error {
	err := validateFileType(part.FileName(), part.Header.Get("Content-Type"), config.Accept)
	if refused, ok := err.(*ValidationError); ok {
		refused.Field = part.FormName()
	}
	return err
}
