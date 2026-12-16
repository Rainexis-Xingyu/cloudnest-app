//go:build integration && darwin

package integration

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"testing"
	"testing/iotest"
	"testing/synctest"
	"time"
)

func TestMacOSNativeUITransferPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		data := bytes.Repeat([]byte("abcdu"), 27000)
		// Multipart parsers use small buffers. Also force short source reads so
		// the next allowance must be based on bytes consumed, not requested.
		r := &nativeUIReadCloser{ReadCloser: io.NopCloser(iotest.HalfReader(bytes.NewReader(data))), context: ctx}
		dst := httptest.NewRecorder()
		w := &nativeUIWriter{ResponseWriter: dst, context: ctx}
		start := time.Now()
		buf := make([]byte, 4096)
		if n, err := r.Read(nil); n != 0 || err != nil {
			t.Fatalf("empty read = %d, %v", n, err)
		}
		if n, err := w.Write(nil); n != 0 || err != nil {
			t.Fatalf("empty write = %d, %v", n, err)
		}
		if time.Since(start) != 0 {
			t.Error("empty calls should not wait")
		}
		start = time.Now()
		if n, err := io.CopyBuffer(w, r, buf); err != nil || n != int64(len(data)) || !bytes.Equal(dst.Body.Bytes(), data) {
			t.Fatalf("copy = %d, %v", n, err)
		}
		// Three 64 KiB allowances in each direction, independent of fragmentation.
		if elapsed := time.Since(start); elapsed != 6*50*time.Millisecond {
			t.Errorf("fragmented transfer took %v, want 300ms", elapsed)
		}
		cancel()
		if n, err := r.Read(buf); n != 0 || !errors.Is(err, context.Canceled) {
			t.Errorf("canceled read = %d, %v", n, err)
		}
		if n, err := w.Write(buf); n != 0 || !errors.Is(err, context.Canceled) {
			t.Errorf("canceled write = %d, %v", n, err)
		}
	})
}

func TestMacOSNativeUIDownloadTrace(t *testing.T) {
	if nativeUIDownloadPath("/api/public/shares/sample-link/download") != "/api/public/shares/:code/download" {
		t.Error("public trace must omit the share code")
	}
	const private = "/api/files/42/download"
	if nativeUIDownloadPath(private) != private {
		t.Error("lost authenticated transfer identifier")
	}
}
