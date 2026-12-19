package http

import (
	"bytes"
	"context"
	"fmt"
	nethttp "net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPDownloadPauseResumeAndIntegrity(t *testing.T) {
	tmpDir := t.TempDir()
	payload := bytes.Repeat([]byte("0123456789abcdef"), 16384) // 256 KB
	var rangeCalls atomic.Int32

	srv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Method == nethttp.MethodHead {
			w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
			w.WriteHeader(nethttp.StatusOK)
			return
		}

		start := 0
		status := nethttp.StatusOK
		if rng := r.Header.Get("Range"); strings.HasPrefix(rng, "bytes=") {
			part := strings.TrimSuffix(strings.TrimPrefix(rng, "bytes="), "-")
			if v, err := strconv.Atoi(part); err == nil && v >= 0 && v < len(payload) {
				start = v
				status = nethttp.StatusPartialContent
				rangeCalls.Add(1)
				w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, len(payload)-1, len(payload)))
			}
		}

		slice := payload[start:]
		w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
		w.WriteHeader(status)

		flusher, _ := w.(nethttp.Flusher)
		for offset := 0; offset < len(slice); offset += 16384 {
			end := offset + 16384
			if end > len(slice) {
				end = len(slice)
			}
			if _, err := w.Write(slice[offset:end]); err != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
			time.Sleep(15 * time.Millisecond)
		}
	}))
	defer srv.Close()

	// Start task, poll GetStats concurrently (checks race safety), then pause mid-way
	task1 := NewTask(TaskOptions{
		ID:      "task-resume-1",
		URL:     srv.URL + "/archive.bin",
		SaveDir: tmpDir,
	})

	if err := task1.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		dl, _, _ := task1.GetStats()
		if dl >= 32768 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	task1.Pause()
	time.Sleep(50 * time.Millisecond)

	partPath := filepath.Join(tmpDir, "archive.bin.part")
	fi, err := os.Stat(partPath)
	if err != nil || fi.Size() <= 0 || fi.Size() >= int64(len(payload)) {
		t.Fatalf("expected partial .part file after pause, err=%v size=%v", err, fi)
	}

	// Resume into a second Task pointing at the same target
	doneCh := make(chan string, 1)
	errCh := make(chan error, 1)
	task2 := NewTask(TaskOptions{
		ID:      "task-resume-1",
		URL:     srv.URL + "/archive.bin",
		SaveDir: tmpDir,
		OnComplete: func(finalPath string, totalBytes int64) {
			doneCh <- finalPath
		},
		OnError: func(err error) {
			errCh <- err
		},
	})
	if err := task2.Start(context.Background()); err != nil {
		t.Fatalf("Resume Start failed: %v", err)
	}

	select {
	case err := <-errCh:
		t.Fatalf("unexpected download error: %v", err)
	case finalPath := <-doneCh:
		if rangeCalls.Load() < 1 {
			t.Fatalf("expected HTTP Range header on resume, got %d range calls", rangeCalls.Load())
		}
		got, err := os.ReadFile(finalPath)
		if err != nil {
			t.Fatalf("failed reading resumed file: %v", err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("resumed file bytes mismatch: got %d bytes, want %d bytes", len(got), len(payload))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for resumed download to complete")
	}
}

func TestHTTPDownloadRejectsErrorStatus(t *testing.T) {
	tmpDir := t.TempDir()
	srv := httptest.NewServer(nethttp.HandlerFunc(func(w nethttp.ResponseWriter, r *nethttp.Request) {
		nethttp.Error(w, "file missing", nethttp.StatusNotFound)
	}))
	defer srv.Close()

	doneCh := make(chan string, 1)
	errCh := make(chan error, 1)
	task := NewTask(TaskOptions{
		ID:      "task-404-1",
		URL:     srv.URL + "/missing.zip",
		SaveDir: tmpDir,
		OnComplete: func(finalPath string, totalBytes int64) {
			doneCh <- finalPath
		},
		OnError: func(err error) {
			errCh <- err
		},
	})
	if err := task.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	select {
	case p := <-doneCh:
		t.Fatalf("expected 404 download to fail, but it completed at %s", p)
	case err := <-errCh:
		if !strings.Contains(err.Error(), "404") {
			t.Fatalf("expected 404 in error message, got %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for 404 error callback")
	}
}
