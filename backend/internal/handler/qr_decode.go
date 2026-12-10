package handler

import (
	"context"
	"errors"
	"image"
	_ "image/gif"  // register GIF decoder
	_ "image/jpeg" // register JPEG decoder
	_ "image/png"  // register PNG decoder
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"backend/internal/qr"
)

const (
	maxImageBytes = 10 << 20
	// multipartOverhead leaves room for boundaries and headers around a max-size file.
	multipartOverhead = 1 << 20
	// maxImagePixels caps width x height, because decoding allocates the full pixel buffer
	// up front: a tiny file can claim a huge canvas. Worst case per decode is about
	// 16M px x (16-24 B for a progressive or CMYK JPEG, 8 B for 16-bit PNG, + ~4 B for the
	// QR scanner) = roughly 300-450 MB,
	// and 16 MP still covers 12 MP phone photos such as 4032x3024.
	maxImagePixels = 16_000_000
	// maxConcurrentDecodes bounds how many images are decoded and scanned at once, so the
	// worst case above is not multiplied by the number of clients.
	maxConcurrentDecodes = 1
	// decodeWaitTimeout bounds how long a request waits for a free decode slot; each waiter
	// holds its parsed upload in memory, so the queue must not grow without limit.
	decodeWaitTimeout = 5 * time.Second
)

// qrDecoder serves QR decoding with a bounded number of concurrent decodes.
type qrDecoder struct {
	slots chan struct{} // counting semaphore
	wait  time.Duration // how long to wait for a slot
}

func newQRDecoder(concurrency int, wait time.Duration) *qrDecoder {
	return &qrDecoder{slots: make(chan struct{}, concurrency), wait: wait}
}

// defaultQRDecoder is shared by all requests, because the limit is process-wide.
var defaultQRDecoder = newQRDecoder(maxConcurrentDecodes, decodeWaitTimeout)

// QRDecode reads the uploaded image and responds with the text of the QR code in it.
func QRDecode(c *gin.Context) {
	defaultQRDecoder.decode(c)
}

func (d *qrDecoder) decode(c *gin.Context) {
	// Cap the body so oversized uploads are rejected without being buffered.
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxImageBytes+multipartOverhead)

	fh, err := c.FormFile("image")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			badRequest(c, "image must be at most 10 MB")
			return
		}
		badRequest(c, "image is required")
		return
	}
	if fh.Size > maxImageBytes {
		badRequest(c, "image must be at most 10 MB")
		return
	}

	f, err := fh.Open()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read QR code"})
		return
	}
	defer f.Close()

	// Read only the header first, so an image claiming a huge canvas is rejected before
	// anything is allocated for it.
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		badRequest(c, "unsupported image format (use PNG, JPEG or GIF)")
		return
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		badRequest(c, "image must be at most 16 megapixels")
		return
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read QR code"})
		return
	}

	ctx, cancel := context.WithTimeout(c.Request.Context(), d.wait)
	defer cancel()
	select {
	case d.slots <- struct{}{}:
		defer func() { <-d.slots }()
	case <-ctx.Done():
		if c.Request.Context().Err() != nil {
			return // the client is gone, so there is nobody to answer
		}
		c.Header("Retry-After", strconv.Itoa(int(decodeWaitTimeout/time.Second)))
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "server busy, try again"})
		return
	}

	img, _, err := image.Decode(f)
	if err != nil {
		badRequest(c, "unsupported image format (use PNG, JPEG or GIF)")
		return
	}

	content, err := qr.Decode(img)
	if err != nil {
		if errors.Is(err, qr.ErrNotFound) {
			c.JSON(http.StatusUnprocessableEntity, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to read QR code"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"content": content})
}
