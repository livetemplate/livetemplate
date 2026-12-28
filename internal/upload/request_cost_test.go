//go:build unix

package upload

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"
	"time"
)

// processorTime is the time that this process used until now.
func processorTime(t *testing.T) time.Duration {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		t.Fatal(err)
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}

// A hostile form needs no more processor time than a normal form of the same size. Core
// refuses too many files only after it wrote the permitted ones, so this case costs as
// much as a form with 1,000 files.
func TestReadCost(t *testing.T) {
	cost := func(t *testing.T, body, boundary string) time.Duration {
		best := time.Hour
		for range 3 {
			target := newTestTarget(t)
			r := formRequest(strings.NewReader(body))
			r.Header.Set("Content-Type", "multipart/form-data; boundary="+boundary)
			start := processorTime(t)
			form, err := (&RequestReader{MaxText: 1 << 20}).Read(httptest.NewRecorder(), r, target.FormTarget)
			best = min(best, processorTime(t)-start)
			if err == nil {
				form.Discard()
			}
			if left := target.onDisk(t); len(left) > 0 {
				t.Errorf("%d files stay", len(left))
			}
		}
		return best
	}
	rows := func(n int, p formPart) string {
		return strings.Repeat(strings.TrimSuffix(formBody(p), formEnd), n) + formEnd
	}
	header := func(content string) formPart {
		return formPart{"form-data; name=a\r\n" + strings.TrimSuffix(content, "\r\n"), ""}
	}
	manyParameters := ""
	for i := range 1_500 {
		manyParameters += fmt.Sprintf("p%d=1; ", i)
	}
	longBoundary := strings.Repeat("X", 4000)

	for name, body := range map[string]string{
		"100,000 fields":                 rows(100_000, text("a", "")),
		"100,000 empty files":            rows(100_000, file("doc", "a.txt", "")),
		"100,000 inputs without a file":  rows(100_000, file("doc", "", "")),
		"100,000 small files":            rows(100_000, file("doc", "a.txt", "a")),
		"a header of 1 MB":               formBody(file("doc", strings.Repeat("a", 1<<20), "a")),
		"many lines in a header":         formBody(header(strings.Repeat("a:\r\n", 1<<18))),
		"many lines in each header":      rows(999, header(strings.Repeat("a:\r\n", 3_000))),
		"many names in each header":      rows(999, formPart{"form-data; name=a" + strings.Repeat("; a*0*=UTF-8''%20", 500), ""}),
		"many parameters in each header": rows(999, formPart{"form-data; name=a; " + strings.TrimSuffix(manyParameters, "; "), ""}),
		"lines before the form":          strings.Repeat("\r\n", 5<<20) + formBody(text("a", "")),
		"lines after the form":           formBody(text("a", "")) + strings.Repeat("\r\n", 5<<20),
		"a file of near boundaries":      formBody(file("doc", "a", strings.Repeat("\r\n--X", 2<<20))),
		"a file of line ends":            formBody(file("doc", "a", strings.Repeat("\r", 10<<20))),
		"a file of encoded line ends":    formBody(formPart{"form-data; name=doc; filename=a\r\nContent-Transfer-Encoding: quoted-printable", strings.Repeat("=\r\n", 3<<20)}),
		"a boundary of 4,000 bytes":      strings.ReplaceAll(formBody(file("doc", "a", strings.Repeat("\r\n--"+longBoundary[:3990], 2_500))), "--XX", "--"+longBoundary),
	} {
		t.Run(name, func(t *testing.T) {
			boundary := "XX"
			if strings.Contains(name, "boundary of") {
				boundary = longBoundary
			}
			hostile := cost(t, body, boundary)
			ordinary := formBody(file("doc", "a", strings.Repeat("a", len(body))))
			if name == "100,000 small files" {
				ordinary = rows(1000, file("doc", "a.txt", "a"))
			}
			normal := cost(t, ordinary, "XX")
			t.Logf("%d KB: %v, and a normal form %v", len(body)>>10, hostile, normal)
			if hostile > 2*normal+20*time.Millisecond {
				t.Errorf("%v, but a normal form needs %v", hostile, normal)
			}
		})
	}
}
