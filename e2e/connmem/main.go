// Command connmem prints the memory that one WebSocket connection costs the
// server.
//
//	go run ./e2e/connmem
//
// It opens many viewers of a page with 20 rows, with and without two streams,
// and reads the memory before the first update and after five. The server is a
// process of its own, so the viewers do not count. It needs Linux.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"text/tabwriter"
)

const (
	updates     = 5
	pageStreams = 2
)

func main() {
	viewers := flag.Int("viewers", 1000, "number of open pages")
	server := flag.Bool("server", false, "run the server (connmem starts it itself)")
	streams := flag.Bool("streams", false, "with -server, give each page its streams")
	flag.Parse()
	var err error
	if *server {
		err = serve(*streams)
	} else {
		err = measure(os.Stdout, *viewers)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "connmem:", err)
		os.Exit(1)
	}
}

func measure(out io.Writer, viewers int) error {
	if viewers < 1 {
		return errors.New("-viewers must be at least 1")
	}
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', tabwriter.AlignRight)
	_, err := fmt.Fprintf(table, "KB for each of %d viewers, after garbage collection\n"+
		"streams\tupdates\theap\tstack\theap+stack\tRSS\tgoroutines\t\n", viewers)
	if err != nil {
		return err
	}
	for _, streams := range []bool{false, true} {
		if err := measurePage(table, viewers, streams); err != nil {
			return err
		}
	}
	return table.Flush()
}

func measurePage(table io.Writer, viewers int, streams bool) (err error) {
	each := 0
	if streams {
		each = pageStreams
	}
	base, stop, err := startServer(streams)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, stop()) }()

	empty, err := readMemory(base)
	if err != nil {
		return err
	}
	row := func(after int) error {
		m, err := readMemory(base)
		if err != nil {
			return err
		}
		kb := func(now, before int64) float64 { return float64(now-before) / float64(viewers) / 1024 }
		heap, stack := kb(m.Heap, empty.Heap), kb(m.Stack, empty.Stack)
		_, err = fmt.Fprintf(table, "%d\t%d\t%.1f\t%.1f\t%.1f\t%.1f\t%.1f\t\n", each, after, heap, stack, heap+stack,
			kb(m.RSS, empty.RSS), float64(m.Goroutines-empty.Goroutines)/float64(viewers))
		return err
	}

	pages, err := openPages(base, viewers)
	defer func() { err = errors.Join(err, closePages(pages)) }()
	if err != nil {
		return err
	}
	if err := waitForStreams(base, viewers*each); err != nil {
		return err
	}
	if err := row(0); err != nil {
		return err
	}
	for n := 1; n <= updates; n++ {
		if err := update(base, pages, streams, n); err != nil {
			return fmt.Errorf("update %d: %w", n, err)
		}
	}
	return row(updates)
}

// startServer starts this program again as the server, which ends when its
// standard input closes: also when the parent dies.
func startServer(streams bool) (base string, stop func() error, err error) {
	self, err := os.Executable()
	if err != nil {
		return "", nil, err
	}
	server := exec.Command(self, "-server", fmt.Sprintf("-streams=%t", streams))
	server.Stderr = os.Stderr
	stdin, err := server.StdinPipe()
	if err != nil {
		return "", nil, err
	}
	stdout, err := server.StdoutPipe()
	if err != nil {
		return "", nil, err
	}
	if err := server.Start(); err != nil {
		return "", nil, err
	}
	stop = func() error { return errors.Join(stdin.Close(), server.Wait()) }
	addr, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		return "", nil, errors.Join(fmt.Errorf("the server gave no address: %w", err), stop())
	}
	return "http://" + strings.TrimSpace(addr), stop, nil
}

func get(url string) ([]byte, error) {
	resp, err := http.Get(url)
	if err != nil {
		return nil, err
	}
	body, err := io.ReadAll(resp.Body)
	if err := errors.Join(err, resp.Body.Close()); err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s: %s", url, resp.Status, body)
	}
	return body, nil
}
