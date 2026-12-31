package inspect

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/chromedp/chromedp"
	"github.com/livetemplate/livetemplate/internal/testutil/partner"
)

// chromeImage is pinned by digest: the recording compares bytes, so a new
// Chrome must come in its own commit with a new recording.
const chromeImage = "chromedp/headless-shell@sha256:5bb2432d550896f4cb4266c367c48d82e6e2ed61f71ced68687bb175d62ce312"

// startChrome runs Chrome in Docker on a host port that Docker picks, and
// returns a chromedp context for one tab. The container is named with the
// prefix inspect-e2e-chrome-, never chrome-e2e-test-, because lvt's tests
// remove each container with that prefix. The test removes only its own
// container. Chrome reaches a server of the test at host.docker.internal.
// docker run pulls the image when it is missing.
func startChrome(t *testing.T, flags ...string) context.Context {
	t.Helper()
	if _, err := exec.LookPath("docker"); err != nil {
		partner.Missing(t, "Docker")
	}
	name := fmt.Sprintf("inspect-e2e-chrome-%d-%d", os.Getpid(), time.Now().UnixNano())
	// TestLargeList needs about 500 MB. At 512m, the kernel killed the tab, and the test waited until its limit.
	out, err := exec.Command("docker", append([]string{"run", "-d", "--rm",
		"--memory", "1g", "--shm-size", "256m",
		"-p", "127.0.0.1::9222",
		"--name", name,
		"--add-host", "host.docker.internal:host-gateway",
		chromeImage,
		"--disable-gpu",
		"--disable-background-timer-throttling",
		"--disable-renderer-backgrounding",
		"--disable-backgrounding-occluded-windows",
		"--disable-features=IntensiveWakeUpThrottling",
	}, flags...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker run: %v\n%s", err, out)
	}
	t.Cleanup(func() { _, _ = exec.Command("docker", "rm", "-f", name).CombinedOutput() })

	out, err = exec.Command("docker", "port", name, "9222/tcp").CombinedOutput()
	if err != nil {
		t.Fatalf("docker port: %v\n%s", err, out)
	}
	devtools := "http://" + strings.TrimSpace(strings.Split(string(out), "\n")[0])
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(60 * time.Second)
	for {
		resp, err := client.Get(devtools + "/json/version")
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			logs, _ := exec.Command("docker", "logs", "--tail", "50", name).CombinedOutput()
			t.Fatalf("Chrome did not start in 60 s at %s: %v\n%s", devtools, err, logs)
		}
		time.Sleep(50 * time.Millisecond)
	}

	alloc, cancelAlloc := chromedp.NewRemoteAllocator(context.Background(), devtools)
	ctx, cancelCtx := chromedp.NewContext(alloc)
	t.Cleanup(func() { cancelCtx(); cancelAlloc() })
	if err := chromedp.Run(ctx); err != nil {
		t.Fatalf("connect to Chrome: %v", err)
	}
	return ctx
}

// serve runs h until the test ends. Chrome in Docker reaches the host at its
// gateway address, not at 127.0.0.1, so the server listens on all interfaces.
func serve(t *testing.T, h http.Handler) (url string) {
	t.Helper()
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return fmt.Sprintf("http://host.docker.internal:%d/", ln.Addr().(*net.TCPAddr).Port)
}

// serveClient serves the client of the test.
func serveClient(mux *http.ServeMux, bundle []byte) {
	mux.HandleFunc("/client.js", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write(bundle)
	})
}

// clientFile is the client of the tests. They never use the client that core
// names, because that one is a release and not the one of this change.
func clientFile(t *testing.T) string {
	t.Helper()
	p := os.Getenv("LVT_CLIENT_BUNDLE")
	if p == "" {
		partner.Missing(t, "LVT_CLIENT_BUNDLE, the file dist/livetemplate-client.browser.js of a client that fits this core")
	}
	return p
}

func clientBundle(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(clientFile(t))
	if err != nil {
		t.Fatal(err)
	}
	return b
}
