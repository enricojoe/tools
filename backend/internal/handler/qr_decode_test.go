package handler

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"backend/internal/qr"
)

func postDecode(t *testing.T, field, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	return postDecodeWith(t, context.Background(), QRDecode, field, filename, data)
}

// postDecodeWith posts to h, which lets tests use a decoder with their own slots and timeout.
func postDecodeWith(t *testing.T, ctx context.Context, h gin.HandlerFunc, field, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if field != "" {
		fw, err := mw.CreateFormFile(field, filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatal(err)
	}

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.POST("/api/qr/decode", h)

	req := httptest.NewRequest(http.MethodPost, "/api/qr/decode", &body).WithContext(ctx)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func qrPNG(t *testing.T, content string) []byte {
	t.Helper()
	b, err := qr.Generate(content, 256, qr.LevelM)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// qrJPEG pastes a QR code onto a larger white canvas and encodes it as JPEG.
func qrJPEG(t *testing.T, content string) []byte {
	t.Helper()
	qrImg, err := png.Decode(bytes.NewReader(qrPNG(t, content)))
	if err != nil {
		t.Fatal(err)
	}
	canvas := image.NewRGBA(image.Rect(0, 0, 800, 600))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(canvas, image.Rect(300, 200, 556, 456), qrImg, image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, canvas, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func blankPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 200, 200))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// hugePNG is a PNG signature and IHDR claiming w x h, with no pixel data.
func hugePNG(w, h uint32) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:], w)
	binary.BigEndian.PutUint32(ihdr[4:], h)
	ihdr[8], ihdr[9] = 8, 2 // 8-bit RGB
	chunk := append([]byte("IHDR"), ihdr...)
	var b bytes.Buffer
	b.WriteString("\x89PNG\r\n\x1a\n")
	_ = binary.Write(&b, binary.BigEndian, uint32(len(ihdr)))
	b.Write(chunk)
	_ = binary.Write(&b, binary.BigEndian, crc32.ChecksumIEEE(chunk))
	return b.Bytes()
}

// hugeGIF is a GIF header and logical screen descriptor claiming w x h, with no frames.
func hugeGIF(w, h uint16) []byte {
	b := []byte("GIF89a")
	b = binary.LittleEndian.AppendUint16(b, w)
	b = binary.LittleEndian.AppendUint16(b, h)
	return append(b, 0, 0, 0) // no global color table, background, aspect ratio
}

// hugeJPEG is SOI, a JFIF header (which lets the decoder stop at the frame header) and a
// baseline SOF0 segment claiming w x h, with no scan data.
func hugeJPEG(w, h uint16) []byte {
	b := []byte{0xff, 0xd8, 0xff, 0xe0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0}
	b = append(b, 0xff, 0xc0, 0x00, 0x11, 8)
	b = binary.BigEndian.AppendUint16(b, h)
	b = binary.BigEndian.AppendUint16(b, w)
	return append(b, 3, 1, 0x11, 0, 2, 0x11, 1, 3, 0x11, 1) // 3 components
}

func TestQRDecode_ImageDimensions(t *testing.T) {
	const wantErr = "image must be at most 16 megapixels"
	tests := []struct {
		name string
		data []byte
	}{
		{"png 100000x100000", hugePNG(100000, 100000)},
		{"png just over the limit", hugePNG(4000, 4001)},
		{"gif 65535x65535", hugeGIF(65535, 65535)},
		{"jpeg 65000x65000", hugeJPEG(65000, 65000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if cfg, _, err := image.DecodeConfig(bytes.NewReader(tt.data)); err != nil {
				t.Fatalf("fixture is not a readable image header: %v", err)
			} else {
				t.Logf("fixture claims %dx%d", cfg.Width, cfg.Height)
			}
			w := postDecode(t, "image", "huge.img", tt.data)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
			}
			var resp struct {
				Error string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("body is not JSON: %v", err)
			}
			if resp.Error != wantErr {
				t.Fatalf("error = %q, want %q", resp.Error, wantErr)
			}
		})
	}
}

func errorOf(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var resp struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("body is not JSON: %v (body %q)", err, w.Body.String())
	}
	return resp.Error
}

func TestQRDecode_AtPixelLimitPassesHeaderCheck(t *testing.T) {
	// 4000x4000 is exactly 16 megapixels: the size check lets it through to the decoder,
	// which then fails on the missing pixel data as an unsupported image.
	w := postDecode(t, "image", "edge.png", hugePNG(4000, 4000))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	if got, want := errorOf(t, w), "unsupported image format (use PNG, JPEG or GIF)"; got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}
}

func TestQRDecode_ContextCancelledWhileWaiting(t *testing.T) {
	d := newQRDecoder(1, time.Minute)
	d.slots <- struct{}{} // the only slot is held
	body := qrPNG(t, "queued")

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- postDecodeWith(t, ctx, d.decode, "image", "qr.png", body) }()

	select {
	case <-done:
		t.Fatal("handler returned while the slot was held and the context was live")
	case <-time.After(50 * time.Millisecond):
	}

	cancel()
	select {
	case w := <-done:
		if w.Body.Len() != 0 || w.Header().Get("Retry-After") != "" {
			t.Fatalf("expected nothing written for a gone client, got %q", w.Body.String())
		}
	case <-time.After(2 * time.Second):
		t.Fatal("handler did not return after the context was cancelled")
	}
	if n := len(d.slots); n != 1 {
		t.Fatalf("slots held = %d, want 1 (the one the test holds)", n)
	}
}

func TestQRDecode_BusyTimesOut(t *testing.T) {
	d := newQRDecoder(1, 50*time.Millisecond)
	d.slots <- struct{}{}

	w := postDecodeWith(t, context.Background(), d.decode, "image", "qr.png", qrPNG(t, "busy"))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body %s)", w.Code, w.Body.String())
	}
	if got := w.Header().Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After = %q, want 5", got)
	}
	if got, want := errorOf(t, w), "server busy, try again"; got != want {
		t.Fatalf("error = %q, want %q", got, want)
	}

	// Freeing the slot lets the next request through, so the timed-out one leaked nothing.
	<-d.slots
	if w := postDecodeWith(t, context.Background(), d.decode, "image", "qr.png", qrPNG(t, "free")); w.Code != http.StatusOK {
		t.Fatalf("status after release = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if n := len(d.slots); n != 0 {
		t.Fatalf("%d slots still held after requests finished", n)
	}
}

func TestQRDecode_ReleasesSlot(t *testing.T) {
	d := newQRDecoder(1, time.Second)
	for range 3 {
		if w := postDecodeWith(t, context.Background(), d.decode, "image", "qr.png", qrPNG(t, "again")); w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	}
	if n := len(d.slots); n != 0 {
		t.Fatalf("%d slots still held after requests finished", n)
	}
}

func TestQRDecode(t *testing.T) {
	tests := []struct {
		name        string
		field       string
		filename    string
		data        []byte
		wantStatus  int
		wantContent string
		wantError   string
	}{
		{"png", "image", "qr.png", qrPNG(t, "https://example.com"), http.StatusOK, "https://example.com", ""},
		{"jpeg in larger canvas", "image", "photo.jpg", qrJPEG(t, "hello camera"), http.StatusOK, "hello camera", ""},
		{"format detected by content not name", "image", "qr.txt", qrPNG(t, "by content"), http.StatusOK, "by content", ""},
		{"missing field", "", "", nil, http.StatusBadRequest, "", "image is required"},
		{"wrong field name", "file", "qr.png", qrPNG(t, "x"), http.StatusBadRequest, "", "image is required"},
		{"not an image", "image", "notes.txt", []byte("just some text"), http.StatusBadRequest, "", "unsupported image format (use PNG, JPEG or GIF)"},
		{"oversized body", "image", "big.png", make([]byte, maxImageBytes+multipartOverhead+1), http.StatusBadRequest, "", "image must be at most 10 MB"},
		{"oversized file", "image", "big.png", make([]byte, maxImageBytes+1), http.StatusBadRequest, "", "image must be at most 10 MB"},
		{"no qr code", "image", "blank.png", blankPNG(t), http.StatusUnprocessableEntity, "", "no QR code found in image"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := postDecode(t, tt.field, tt.filename, tt.data)
			if w.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tt.wantStatus, w.Body.String())
			}
			var resp struct {
				Content string `json:"content"`
				Error   string `json:"error"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
				t.Fatalf("body is not JSON: %v", err)
			}
			if resp.Content != tt.wantContent {
				t.Fatalf("content = %q, want %q", resp.Content, tt.wantContent)
			}
			if resp.Error != tt.wantError {
				t.Fatalf("error = %q, want %q", resp.Error, tt.wantError)
			}
		})
	}
}
