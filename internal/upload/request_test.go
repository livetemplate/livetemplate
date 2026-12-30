package upload

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/livetemplate/livetemplate/internal/uploadtypes"
)

// formPart is a text, or a file if disposition has a file name.
type formPart struct{ disposition, content string }

func text(name, content string) formPart {
	return formPart{fmt.Sprintf(`form-data; name="%s"`, name), content}
}

func file(field, name, content string) formPart {
	return formPart{fmt.Sprintf("form-data; name=\"%s\"; filename=\"%s\"\r\nContent-Type: text/plain", field, name), content}
}

const formEnd = "--XX--\r\n"

func formBody(parts ...formPart) string {
	var b strings.Builder
	for _, p := range parts {
		fmt.Fprintf(&b, "--XX\r\nContent-Disposition: %s\r\n\r\n%s\r\n", p.disposition, p.content)
	}
	return b.String() + formEnd
}

func formRequest(body io.Reader) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/", body)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=XX")
	return r
}

// testTarget has a field of each mode, and two folders in a new one.
type testTarget struct {
	FormTarget
	root    string
	streams []string // the content that Stream got, after what came before it
}

func newTestTarget(t testing.TB) *testTarget {
	root := t.TempDir()
	fields := map[string]uploadtypes.UploadConfig{
		"doc":    {},
		"small":  {MaxFileSize: 5, MaxEntries: 2, Accept: []string{"text/*"}},
		"kept":   {Dir: filepath.Join(root, "app")},
		"stream": {Mode: uploadtypes.UploadModeProxied, MaxFileSize: 10_000},
		"direct": {Mode: uploadtypes.UploadModeDirect},
		"pic":    {Mode: uploadtypes.UploadModePreview, MaxFileSize: 5},
	}
	target := &testTarget{root: root}
	target.FormTarget = FormTarget{
		Folder: filepath.Join(root, "request"),
		Config: func(field string) (uploadtypes.UploadConfig, bool) { c, ok := fields[field]; return c, ok },
		Stream: func(file FormFile, content io.Reader, before *Form) error {
			got, err := io.ReadAll(content)
			seen := fmt.Sprint(before.Texts)
			for _, f := range before.Files {
				seen += fmt.Sprintf(" %s:%s", f.Field, f.ClientName)
			}
			target.streams = append(target.streams, fmt.Sprintf("%s %s", seen, got))
			file.ExternalRef = "ref"
			return err
		},
	}
	return target
}

// onDisk returns the content of each file below the two folders.
func (tt *testTarget) onDisk(t testing.TB) (files []string) {
	t.Helper()
	err := filepath.WalkDir(tt.root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		content, err := os.ReadFile(path)
		files = append(files, string(content))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func (tt *testTarget) read(r *http.Request) (*Form, error) {
	return new(RequestReader).Read(httptest.NewRecorder(), r, tt.FormTarget)
}

// describe shows a file with its content on the disk.
func describe(t *testing.T, f FormFile) string {
	t.Helper()
	if !f.Valid || !f.Done || f.ID == "" || f.ClientType != "text/plain" {
		t.Errorf("%s: %+v", f.Field, f.UploadEntry)
	}
	stored := ""
	if f.TempPath != "" {
		content, err := os.ReadFile(f.TempPath)
		if err != nil {
			t.Error(err)
		}
		stored = " " + string(content)
	}
	return fmt.Sprintf("%s %s %d%s%s", f.Field, f.ClientName, f.ClientSize, stored, f.ExternalRef)
}

func TestReadRequest(t *testing.T) {
	large := strings.Repeat("\r\n--X", 30_000)
	for _, tc := range []struct {
		name    string
		parts   []formPart
		texts   map[string][]string
		files   []string
		parsed  []string // the files after middleware, if they are different
		streams []string
	}{
		{name: "only texts", parts: []formPart{text("a", "1"), text("b", ""), text("a", "2\r\n")},
			texts: map[string][]string{"a": {"1", "2\r\n"}, "b": {""}}},
		{name: "a file", parts: []formPart{file("doc", "a.txt", "aaa")}, files: []string{"doc a.txt 3 aaa"}},
		{name: "a file in a folder of the app", parts: []formPart{file("kept", "a.txt", "aaa")}, files: []string{"kept a.txt 3 aaa"}},
		{name: "a large file", parts: []formPart{file("doc", "a.txt", large)}, files: []string{"doc a.txt 150000 " + large}},
		{name: "a file of exactly the largest size", parts: []formPart{file("small", "a.txt", "aaaaa")}, files: []string{"small a.txt 5 aaaaa"}},
		{name: "a file for the app", parts: []formPart{text("id", "7"), file("stream", "a.txt", "aaa")},
			texts: map[string][]string{"id": {"7"}}, files: []string{"stream a.txt 3ref"}, streams: []string{"map[id:[7]] aaa"}},
		{name: "a file for the app after other files", parts: []formPart{file("doc", "1", "a"), file("kept", "2", "b"), file("stream", "3", "c"), file("stream", "4", "d")},
			files: []string{"doc 1 1 a", "kept 2 1 b", "stream 3 1ref", "stream 4 1ref"}, streams: []string{"map[] doc:1 kept:2 c", "map[] doc:1 kept:2 stream:3 d"}},
		{name: "a direct field without JavaScript", parts: []formPart{file("direct", "a.txt", "aaa")}, files: []string{"direct a.txt 3 aaa"}},
		{name: "a preview", parts: []formPart{file("pic", "a.txt", "aaa")}, files: []string{"pic a.txt 3"}},
		{name: "two files with one name", parts: []formPart{file("doc", "a.txt", "one"), file("doc", "a.txt", "two")},
			files: []string{"doc a.txt 3 one", "doc a.txt 3 two"}},
		{name: "the files of two fields", parts: []formPart{file("kept", "1", "a"), file("doc", "2", "b"), file("kept", "3", "c")},
			files:  []string{"kept 1 1 a", "doc 2 1 b", "kept 3 1 c"},
			parsed: []string{"doc 2 1 b", "kept 1 1 a", "kept 3 1 c"}},
		{name: "a text after the file", parts: []formPart{file("stream", "a.txt", "aaa"), text("id", "7")},
			texts: map[string][]string{"id": {"7"}}, files: []string{"stream a.txt 3ref"}, streams: []string{"map[] aaa"}},
		{name: "inputs without a file", parts: []formPart{file("doc", "", ""), text("save", ""), file("kept", "", "")},
			texts: map[string][]string{"save": {""}}},
		{name: "a name with a path", parts: []formPart{file("doc", "../../etc/passwd", "aaa")}, files: []string{"doc passwd 3 aaa"}},
		{name: "a name in the long form", parts: []formPart{{"form-data; name=doc; filename=a; filename*=UTF-8''%2e%2e%2f%c3%a4.txt\r\nContent-Type: text/plain", "aaa"}},
			files: []string{"doc ä.txt 3 aaa"}},
	} {
		for _, middleware := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, middleware %v", tc.name, middleware), func(t *testing.T) {
				target, r := newTestTarget(t), formRequest(strings.NewReader(formBody(tc.parts...)))
				files, streams := tc.files, tc.streams
				if middleware {
					if err := r.ParseMultipartForm(1); err != nil {
						t.Fatal(err)
					}
					defer func() { _ = r.MultipartForm.RemoveAll() }()
					if tc.parsed != nil {
						files = tc.parsed
					}
					if tc.name == "a text after the file" {
						streams = []string{"map[id:[7]] aaa"}
					}
				}
				form, err := target.read(r)
				if err != nil {
					t.Fatal(err)
				}
				if len(form.Texts)+len(tc.texts) > 0 && !reflect.DeepEqual(form.Texts, tc.texts) {
					t.Errorf("texts %q, want %q", form.Texts, tc.texts)
				}
				var got []string
				for _, f := range form.Files {
					got = append(got, describe(t, f))
				}
				if !reflect.DeepEqual(got, files) || !reflect.DeepEqual(target.streams, streams) {
					t.Errorf("files %.200q and for the app %q, want %.200q and %q", got, target.streams, files, streams)
				}
				form.Discard()
				if left := target.onDisk(t); len(left) > 0 {
					t.Errorf("%d files stay after Discard", len(left))
				}
			})
		}
	}
}

func TestReadRequestAfterMiddleware(t *testing.T) {
	body := formBody(file("mine", "a.txt", "aaa"), text("id", "7"))
	t.Run("a file of the middleware", func(t *testing.T) {
		r := formRequest(strings.NewReader(body))
		if err := r.ParseMultipartForm(1); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.MultipartForm.RemoveAll() }()
		form, err := newTestTarget(t).read(r)
		if err != nil || len(form.Files) != 0 || form.Texts["id"][0] != "7" {
			t.Fatalf("%+v, %v", form, err)
		}
		mine, err := r.MultipartForm.File["mine"][0].Open()
		if err != nil {
			t.Fatalf("the middleware lost its file: %v", err)
		}
		_ = mine.Close()
	})
	t.Run("the middleware used MultipartReader", func(t *testing.T) {
		r := formRequest(strings.NewReader(body))
		if _, err := r.MultipartReader(); err != nil {
			t.Fatal(err)
		}
		if form, err := newTestTarget(t).read(r); err == nil {
			t.Errorf("got the form %+v, but its files are gone", form)
		}
	})
}

// A middleware can read a part of the form and not say it. The rest is no whole form.
func TestReadAfterHalfAForm(t *testing.T) {
	parts := []formPart{text("name", "Miller")}
	for i := range 1500 {
		parts = append(parts, text(fmt.Sprintf("row%d", i), "a"))
	}
	long := formBody(append(parts, file("doc", "a.txt", "aaa"))...)
	short := formBody(text("name", "Miller"), text("save", ""))
	for _, tc := range []struct {
		name, body string
		middleware func(*http.Request)
		err        error
	}{
		{"FormValue stops after 1,000 fields", long, func(r *http.Request) { _ = r.FormValue("_method") }, errStartMissing},
		{"it reads 20 bytes", short, func(r *http.Request) { _, _ = io.CopyN(io.Discard, r.Body, 20) }, errStartMissing},
		{"it reads the first field", short, func(r *http.Request) {
			_, _ = io.CopyN(io.Discard, r.Body, int64(len(formBody(text("name", "Miller")))-len(formEnd)))
		}, errStartMissing},
		{"it reads nothing", long, func(*http.Request) {}, ErrFormTooLarge},
		{"it reads nothing of a short form", short, func(*http.Request) {}, nil},
		{"a line end before the form", "\r\n" + short, func(*http.Request) {}, nil},
	} {
		for _, length := range []bool{true, false} {
			if !length && tc.name == "it reads the first field" {
				continue // then nothing shows that a field is missing
			}
			t.Run(fmt.Sprintf("%s, length %t", tc.name, length), func(t *testing.T) {
				target, r := newTestTarget(t), formRequest(strings.NewReader(tc.body))
				if !length {
					r.ContentLength = -1
				}
				tc.middleware(r)
				form, err := target.read(r)
				if err != tc.err || (form == nil) != (err != nil) {
					t.Errorf("the form %+v and the error %v, want %v", form, err, tc.err)
				}
				if left := target.onDisk(t); len(left) > 0 {
					t.Errorf("%d files stay", len(left))
				}
			})
		}
	}
}

// The app can change TempPath. Core removes only the file that it made, and an app that
// clears TempPath keeps this file.
func TestReadDiscardsOnlyItsFile(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(path, mine string) (newPath string)
		want []string
	}{
		{"the app has the same file", func(path, mine string) string { _ = os.Remove(path); return mine }, []string{"mine"}},
		{"the app has the same file, and leaves the new one", func(_, mine string) string { return mine }, []string{"mine"}},
		{"the app moves the file", func(path, mine string) string { _ = os.Rename(path, mine+"2"); return mine + "2" }, []string{"mine", "new"}},
		{"the app clears the path to keep the file", func(string, string) string { return "" }, []string{"mine", "new"}},
	} {
		for _, inStream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, in Stream %t", tc.name, inStream), func(t *testing.T) {
				target := newTestTarget(t)
				mine := filepath.Join(target.root, "mine")
				if err := os.WriteFile(mine, []byte("mine"), 0o600); err != nil {
					t.Fatal(err)
				}
				parts := []formPart{file("kept", "a.txt", "new")}
				change := func(form *Form) { form.Files[0].TempPath = tc.do(form.Files[0].TempPath, mine) }
				if inStream {
					target.Stream = func(file FormFile, _ io.Reader, before *Form) error {
						change(before)
						file.TempPath = mine // core made no file for this one
						return nil
					}
					parts = append(parts, file("stream", "b.txt", "b"), file("other", "c.txt", "c"))
				}
				form, err := target.read(formRequest(strings.NewReader(formBody(parts...))))
				if (err != nil) != inStream {
					t.Fatal(err)
				}
				if !inStream {
					change(form)
					form.Discard()
				}
				got := target.onDisk(t)
				slices.Sort(got)
				if !slices.Equal(got, tc.want) {
					t.Errorf("the files %q stay, want %q", got, tc.want)
				}
			})
		}
	}
}

func TestReadLimits(t *testing.T) {
	const maxText = 1 << 20
	many := func(n int, p formPart) (parts []formPart) {
		for range n {
			parts = append(parts, p)
		}
		return parts
	}
	encoded := func(name string) formPart {
		return formPart{"form-data; name=doc; filename*=UTF-8''" + name, "aaa"}
	}
	var refused *ValidationError
	for _, tc := range []struct {
		name  string
		parts []formPart
		field string // of the refused file
		err   string
		is    error
	}{
		{name: "too large", parts: []formPart{file("small", "a.txt", "aaaaaa")}, field: "small", err: "exceeds maximum"},
		{name: "much too large", parts: []formPart{file("small", "a.txt", strings.Repeat("a", 1<<20))}, field: "small", err: "exceeds maximum"},
		{name: "too large for the app", parts: []formPart{file("stream", "a.txt", strings.Repeat("a", 10_001))}, field: "stream", err: "exceeds maximum"},
		{name: "too large for a preview", parts: []formPart{file("pic", "a.txt", "aaaaaa")}, field: "pic", err: "exceeds maximum"},
		{name: "wrong type", parts: []formPart{{"form-data; name=small; filename=a.png\r\nContent-Type: image/png", "aaa"}}, field: "small", err: "not accepted"},
		{name: "a long type", parts: []formPart{{"form-data; name=doc; filename=a\r\nContent-Type: " + strings.Repeat("a", 256), "aaa"}}, field: "doc", err: "too long"},
		{name: "too many files", parts: many(3, file("small", "a.txt", "aaa")), field: "small", err: "too many files: 3 exceeds maximum 2"},
		{name: "too many files of a field without a limit", parts: many(1001, file("doc", "a.txt", "a")), field: "doc", err: "too many files: 1001 exceeds maximum 1000"},
		{name: "an empty file", parts: []formPart{file("doc", "a.txt", "")}, field: "doc", err: "the file is empty"},
		{name: "an empty file for the app", parts: []formPart{file("stream", "a.txt", "")}, field: "stream", err: "the file is empty"},
		{name: "an undeclared field", parts: []formPart{file("other", "a.txt", "aaa")}, field: "other", err: "not configured"},
		{name: "a file without a name", parts: []formPart{file("doc", "", "aaa")}, field: "doc", err: "no name"},
		{name: "the name ..", parts: []formPart{file("doc", "a/..", "aaa")}, field: "doc", err: "name is not valid"},
		{name: "the name /", parts: []formPart{file("doc", "/", "aaa")}, field: "doc", err: "name is not valid"},
		{name: "a NUL byte in the name", parts: []formPart{encoded("a%00.txt")}, field: "doc", err: "name is not valid"},
		{name: "a NUL byte in the header", parts: []formPart{file("doc", "a\x00.txt", "aaa")}, err: "malformed MIME header"},
		{name: "a long name", parts: []formPart{file("doc", strings.Repeat("a", 1025), "aaa")}, field: "doc", err: "name is not valid"},
		{name: "a header that core cannot read", parts: []formPart{{"form-data; name=\"doc", "aaa"}}, err: "mime"},
		{name: "a file that core does not decode", parts: []formPart{{"form-data; name=doc; filename=a\r\nContent-Transfer-Encoding: quoted-printable", "a=3D"}}, err: "quoted-printable"},
		{name: "no form-data", parts: []formPart{{"attachment; name=doc; filename=a", "aaa"}}, err: "not form-data"},
		{name: "a header of 1 MB", parts: []formPart{file("doc", strings.Repeat("a", 1<<20), "aaa")}, is: ErrFormTooLarge},
		{name: "one long text", parts: []formPart{text("a", strings.Repeat("a", maxText))}, is: ErrFormTooLarge},
		{name: "many texts together", parts: many(20, text("a", strings.Repeat("a", maxText/20))), is: ErrFormTooLarge},
		{name: "1,001 texts", parts: many(1001, text("a", "")), is: ErrFormTooLarge},
		{name: "1,001 inputs without a file", parts: many(1001, file("doc", "", "")), is: ErrFormTooLarge},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := newTestTarget(t)
			parts := append([]formPart{file("kept", "a.txt", "aaa"), file("doc", "a.txt", "aaa")}, tc.parts...)
			if tc.field == "doc" && len(tc.parts) > 1 {
				parts = tc.parts
			}
			rr := &RequestReader{MaxText: maxText}
			form, err := rr.Read(httptest.NewRecorder(), formRequest(strings.NewReader(formBody(parts...))), target.FormTarget)
			if form != nil || err == nil {
				t.Fatalf("got the form %+v and the error %v", form, err)
			}
			field := ""
			if errors.As(err, &refused) {
				field = refused.Field
			}
			if field != tc.field || !strings.Contains(err.Error(), tc.err) || tc.is != nil && !errors.Is(err, tc.is) {
				t.Errorf("field %q and the error %.200v, want %q and %q %v", field, err, tc.field, tc.err, tc.is)
			}
			if left := target.onDisk(t); len(left) > 0 {
				t.Errorf("%d files stay", len(left))
			}
		})
	}

	t.Run("the largest form that core takes", func(t *testing.T) {
		target := newTestTarget(t)
		parts := append(many(999, text("a", "")), text("b", strings.Repeat("b", maxText-1000)))
		parts = append(parts, many(1000, file("doc", strings.Repeat("a", 1024), "a"))...)
		rr := &RequestReader{MaxText: maxText}
		form, err := rr.Read(httptest.NewRecorder(), formRequest(strings.NewReader(formBody(parts...))), target.FormTarget)
		if err != nil || len(form.Texts["a"]) != 999 || len(form.Files) != 1000 {
			t.Fatalf("%v", err)
		}
	})
	t.Run("the largest number as a limit", func(t *testing.T) {
		rr := &RequestReader{MaxText: math.MaxInt64}
		form, err := rr.Read(httptest.NewRecorder(), formRequest(strings.NewReader(formBody(text("a", "1")))), newTestTarget(t).FormTarget)
		if err != nil || form.Texts["a"][0] != "1" {
			t.Errorf("%+v, %v", form, err)
		}
	})
	t.Run("an app without a limit for its messages", func(t *testing.T) {
		for size, want := range map[int]error{41 << 20: nil, 42 << 20: ErrFormTooLarge} {
			body := formBody(text("a", strings.Repeat("a", size)))
			if _, err := newTestTarget(t).read(formRequest(strings.NewReader(body))); err != want {
				t.Errorf("%d bytes: %v, want %v", size, err, want)
			}
		}
	})
}

// The app can lose an error of the file. The form is refused also then.
func TestReadStreamErrors(t *testing.T) {
	appError := errors.New("the storage is full")
	whole := formBody(file("kept", "k", "kkk"), file("stream", "a.txt", strings.Repeat("a", 9_000)))
	large := formBody(file("kept", "k", "kkk"), file("stream", "a.txt", strings.Repeat("a", 10_001)))
	cut := whole[:len(whole)-100]
	ignore := func(_ FormFile, content io.Reader, _ *Form) error {
		_, _ = io.Copy(io.Discard, content)
		_, _ = io.Copy(io.Discard, content)
		return nil
	}
	for _, tc := range []struct {
		name, body string
		stream     func(FormFile, io.Reader, *Form) error
		want       string
	}{
		{"an error of the app", whole, func(FormFile, io.Reader, *Form) error { return appError }, appError.Error()},
		{"an error of the app for a large file", large, func(_ FormFile, content io.Reader, _ *Form) error {
			_, _ = io.Copy(io.Discard, content)
			return appError
		}, appError.Error()},
		{"the app loses the end of the file", cut, ignore, "failed to read an uploaded file: unexpected EOF"},
		{"the app loses the size", large, ignore, "stream: file exceeds maximum size of 10000 bytes"},
		{"the app reads nothing", large, func(FormFile, io.Reader, *Form) error { return nil }, "stream: file exceeds maximum size of 10000 bytes"},
		{"the app panics", whole, func(FormFile, io.Reader, *Form) error { panic("boom") }, "boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := newTestTarget(t)
			target.Stream = tc.stream
			err := func() (err error) {
				defer func() {
					if p := recover(); p != nil {
						err = fmt.Errorf("%v", p)
					}
				}()
				_, err = target.read(formRequest(strings.NewReader(tc.body)))
				return err
			}()
			if err == nil || err.Error() != tc.want {
				t.Errorf("got %v, want %s", err, tc.want)
			}
			if left := target.onDisk(t); len(left) > 0 {
				t.Errorf("%d files stay", len(left))
			}
		})
	}
}

func TestReadStreamSize(t *testing.T) {
	target := newTestTarget(t)
	var first int
	target.Stream = func(_ FormFile, content io.Reader, _ *Form) error {
		var err error
		first, err = content.Read(make([]byte, 512))
		return err
	}
	form, err := target.read(formRequest(strings.NewReader(formBody(file("stream", "a", strings.Repeat("a", 9_000))))))
	if err != nil || first != 512 || form.Files[0].ClientSize != 9_000 {
		t.Errorf("the first read has %d bytes, and the form is %+v, %v", first, form, err)
	}
}

func TestReadCutBody(t *testing.T) {
	body := formBody(text("id", "7"), file("kept", "a.txt", "aaa"), file("stream", "a.txt", "aaa"), file("pic", "a.txt", "aaa"), file("doc", "", ""), text("save", ""))
	whole := strings.LastIndex(body, "--XX--") + len("--XX--")
	for i := range len(body) + 1 {
		if i == len(body)-1 {
			continue // net/http also refuses a last line with only the "\r"
		}
		target := newTestTarget(t)
		form, err := target.read(formRequest(strings.NewReader(body[:i])))
		left := target.onDisk(t)
		if i < whole && (err == nil || len(left) > 0) {
			t.Errorf("a body that ends after %q gives the form %+v, and %d files stay", body[:i], form, len(left))
		}
		if i >= whole && (err != nil || len(left) != 1 || len(form.Files) != 3) {
			t.Errorf("a whole form gives %+v, %v", form, err)
		}
	}
}

// block repeats one block of bytes, so that a test does not hold a large file.
type block struct {
	data []byte
	at   int
}

func (b *block) Read(p []byte) (int, error) {
	n := copy(p, b.data[b.at:])
	b.at = (b.at + n) % len(b.data)
	return n, nil
}

func TestReadLargeFile(t *testing.T) {
	const size = 200 << 20
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	head, tail, _ := strings.Cut(formBody(file("doc", "a.bin", "|")), "|")
	content := &block{data: bytes.Repeat([]byte("abc\r\n--X\x00\xff"), 9_973)}
	target := newTestTarget(t)
	r := formRequest(io.MultiReader(strings.NewReader(head), io.LimitReader(content, size), strings.NewReader(tail)))

	written := writtenBytes()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	form, err := target.read(r)
	runtime.ReadMemStats(&after)
	written = writtenBytes() - written

	if err != nil {
		t.Fatal(err)
	}
	defer form.Discard()
	if info, err := os.Stat(form.Files[0].TempPath); err != nil || info.Size() != size {
		t.Fatalf("%+v, %v", info, err)
	}
	// All allocations together, so the memory in use was never higher.
	if used := after.TotalAlloc - before.TotalAlloc; used > 5<<20 {
		t.Errorf("a file of 200 MB needs %d KB of memory", used>>10)
	}
	if written > size+size/10 || written > 0 && written < size {
		t.Errorf("core wrote %d bytes for a file of %d bytes", written, size)
	}
	if left, _ := filepath.Glob(filepath.Join(temp, "multipart-*")); len(left) > 0 {
		t.Errorf("net/http wrote the files %q", left)
	}
}

// writtenBytes is how much this process wrote, or 0 if the system does not say it.
func writtenBytes() (n int) {
	data, _ := os.ReadFile("/proc/self/io")
	_, line, _ := strings.Cut(string(data), "wchar: ")
	_, _ = fmt.Sscan(line, &n)
	return n
}

// The rules for these names changed between two versions of Go. Core takes each form that
// net/http takes, with the same texts and files, for the version that compiles it.
func TestReadNamesAsNetHTTP(t *testing.T) {
	for _, header := range []string{
		"name=doc; filename*0=a; filename*1=b",
		"name=doc; filename*0*=UTF-8''a; filename*1=b",
		"name=doc; filename=a; filename*0=b",
		"name=doc; filename=a; filename*=UTF-8''b",
		"name=doc; filename*=latin1''b",
		"name*0=d; name*1=oc; filename=a",
		"name*0=d; name*1=oc",
		"name*=UTF-8''doc; filename=a",
		"name*=UTF-8''doc",
		"name=doc; name*=UTF-8''kept; filename=a",
		"name=doc; name*=UTF-8''kept",
		"name=\"\"; filename=a",
		"name=\"\"",
		"filename=a",
	} {
		t.Run(header, func(t *testing.T) {
			body := formBody(formPart{"form-data; " + header, "aaa"}, text("id", "7"))
			std, err := multipart.NewReader(strings.NewReader(body), "XX").ReadForm(1 << 20)
			if err != nil {
				t.Fatal(err)
			}
			form, err := newTestTarget(t).read(formRequest(strings.NewReader(body)))
			if err != nil {
				t.Fatalf("core refuses the form %+v: %v", std, err)
			}
			if !reflect.DeepEqual(form.Texts, std.Value) {
				t.Errorf("texts %q, want %q", form.Texts, std.Value)
			}
			var got, want []string
			for _, file := range form.Files {
				got = append(got, file.Field+" "+file.ClientName)
			}
			for field, files := range std.File {
				want = append(want, field+" "+files[0].Filename)
			}
			if !slices.Equal(got, want) {
				t.Errorf("files %q, want %q", got, want)
			}
		})
	}
}

func FuzzReadRequest(f *testing.F) {
	whole := formBody(text("id", "7"), file("doc", "a.txt", "aaa"), file("doc", "", ""), text("save", ""))
	for _, seed := range []string{
		whole,
		whole[:len(whole)-len(formEnd)],
		whole[:len(whole)/2],
		strings.ReplaceAll(whole, "\r\n", "\n"),
		strings.Replace(whole, "--XX", "--XY", 2),
		strings.Replace(whole, "\r\n\r\n", "\r\n", 1),
		"no form at all\r\n" + whole + "and more",
		formBody(file("doc", "../../a", "aaa"), file("doc", "..", "aaa"), file("../doc", "a", "aaa")),
		formBody(file("doc", "a\x00b", "aaa")),
		formBody(formPart{"form-data; name=doc; filename*=UTF-8''%2e%2e%2fa%00b", "aaa"}),
		formBody(formPart{"form-data; name=doc; filename*0=a; filename*1=b", "\r\n--X\r\n--XX-"}),
		formBody(formPart{"form-data; name=doc; filename=a\r\nContent-Transfer-Encoding: quoted-printable", "a=3Db=\r\nc"}),
		formBody(formPart{"attachment; name=doc; filename=a", "aaa"}),
		"--XX\r\n" + strings.Repeat("a:\r\n", 100),
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		target := newTestTarget(t)
		form, err := target.read(formRequest(bytes.NewReader(body)))
		if err != nil {
			if left := target.onDisk(t); len(left) > 0 {
				t.Fatalf("%v, and %d files stay", err, len(left))
			}
			return
		}
		std, err := multipart.NewReader(bytes.NewReader(body), "XX").ReadForm(1 << 20)
		if err != nil {
			t.Fatalf("net/http does not take this form: %v", err)
		}
		for name, texts := range std.Value {
			if got := form.Texts[name]; strings.Join(got, "") != strings.Join(texts, "") {
				t.Errorf("the texts of %q are %q, want %q", name, got, texts)
			}
		}
		for _, file := range form.Files {
			if file.TempPath == "" {
				continue
			}
			if rel, err := filepath.Rel(target.root, file.TempPath); err != nil || strings.HasPrefix(rel, "..") {
				t.Fatalf("the file %q is outside the folder", file.TempPath)
			}
			header := std.File[file.Field][0]
			std.File[file.Field] = std.File[file.Field][1:]
			src, err := header.Open()
			if err != nil {
				t.Fatal(err)
			}
			want, _ := io.ReadAll(src)
			got, err := os.ReadFile(file.TempPath)
			if err := cmp.Or(err, src.Close()); err != nil || !bytes.Equal(got, want) || header.Filename != file.ClientName {
				t.Errorf("the file %q has %q, want %q with %q (%v)", file.ClientName, got, header.Filename, want, err)
			}
		}
	})
}
