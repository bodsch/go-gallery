package thumbs

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"image"
	"image/jpeg"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "image/gif"
	_ "image/png"

	// webp decoder
	_ "golang.org/x/image/webp"
)

type Service struct {
	root       string
	cacheDir   string
	maxW, maxH int
	mu         sync.Mutex
}

func New(galleryRoot string, maxW, maxH int) *Service {
	td := filepath.Join(galleryRoot, ".thumbs")
	_ = os.MkdirAll(td, 0o755)
	return &Service{
		root:     galleryRoot,
		cacheDir: td,
		maxW:     maxW,
		maxH:     maxH,
	}
}

func (s *Service) Serve(w http.ResponseWriter, r *http.Request, srcPath string) {
	dst := filepath.Join(s.cacheDir, hashPath(srcPath)+".jpg")

	// use cached if fresh
	if fresh(dst, srcPath) {
		serveFile(w, r, dst, "image/jpeg")
		return
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if fresh(dst, srcPath) {
		serveFile(w, r, dst, "image/jpeg")
		return
	}

	img, _, err := loadImage(srcPath)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	thumb := resizeFit(img, s.maxW, s.maxH)
	if err := saveJPEG(dst, thumb, 80); err != nil {
		http.Error(w, "thumb cache write", 500)
		return
	}
	serveFile(w, r, dst, "image/jpeg")
}

func fresh(dst, src string) bool {
	dstInfo, err1 := os.Stat(dst)
	if err1 != nil {
		return false
	}
	srcInfo, err2 := os.Stat(src)
	if err2 != nil {
		return false
	}
	return dstInfo.ModTime().After(srcInfo.ModTime())
}

func hashPath(p string) string {
	sum := sha256.Sum256([]byte(p))
	return base64.RawURLEncoding.EncodeToString(sum[:])[:22]
}

func loadImage(path string) (image.Image, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer f.Close()
	return image.Decode(f)
}

func saveJPEG(path string, img image.Image, quality int) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}

func serveFile(w http.ResponseWriter, r *http.Request, path, ct string) {
	f, err := os.Open(path)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	if ct == "" {
		ct = mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
		if ct == "" {
			ct = "application/octet-stream"
		}
	}
	w.Header().Set("Content-Type", ct)
	http.ServeContent(w, r, filepath.Base(path), time.Now(), f)
}

func resizeFit(src image.Image, maxW, maxH int) image.Image {
	b := src.Bounds()
	w := b.Dx()
	h := b.Dy()
	scaleW := float64(maxW) / float64(w)
	scaleH := float64(maxH) / float64(h)
	scale := scaleW
	if scaleH < scale {
		scale = scaleH
	}
	if scale >= 1 {
		return src
	}
	nw := int(float64(w) * scale)
	nh := int(float64(h) * scale)
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		for x := 0; x < nw; x++ {
			sx := int(float64(x) / float64(nw) * float64(w))
			sy := int(float64(y) / float64(nh) * float64(h))
			dst.Set(x, y, src.At(sx, sy))
		}
	}
	return dst
}
