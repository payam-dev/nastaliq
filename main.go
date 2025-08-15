package main

import (
	"database/sql"
	"embed"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/cors"
	"github.com/tdewolff/canvas"
	"github.com/tdewolff/canvas/renderers"
	_ "modernc.org/sqlite"
)

//go:embed web/*
var webFS embed.FS

type RenderRequest struct {
	Text    string  `json:"text"`
	SizePt  float64 `json:"sizePt"`
	WidthMM float64 `json:"widthMM"`
	Padding float64 `json:"paddingMM"`
	Color   string  `json:"color"`
	BG      string  `json:"bg"`
	DPI     float64 `json:"dpi"`
	Format  string  `json:"format"` // png|svg
	Save    bool    `json:"save"`
}

type RenderRow struct {
	ID        int64     `json:"id"`
	Text      string    `json:"text"`
	Format    string    `json:"format"`
	Color     string    `json:"color"`
	BG        string    `json:"bg"`
	SizePt    float64   `json:"size_pt"`
	WidthMM   float64   `json:"width_mm"`
	PaddingMM float64   `json:"padding_mm"`
	DPI       float64   `json:"dpi"`
	Filename  string    `json:"filename"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	db         *sql.DB
	storageDir = "storage"
	rendersDir = filepath.Join(storageDir, "renders")
	uploadsDir = filepath.Join(storageDir, "uploads")
	fontFamily *canvas.FontFamily

	limiter = newRateLimiter(10, 20) // 10 rps, burst 20
)

// --------------- rate limit ---------------
type tokenBucket struct {
	tokens float64
	last   time.Time
	mu     sync.Mutex
}
type rateLimiter struct {
	rate, burst float64
	mu          sync.Mutex
	m           map[string]*tokenBucket
}

func newRateLimiter(rate, burst float64) *rateLimiter {
	return &rateLimiter{rate: rate, burst: burst, m: map[string]*tokenBucket{}}
}
func (rl *rateLimiter) Allow(key string) bool {
	rl.mu.Lock()
	b, ok := rl.m[key]
	if !ok {
		b = &tokenBucket{tokens: rl.burst, last: time.Now()}
		rl.m[key] = b
	}
	rl.mu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	now := time.Now()
	delta := now.Sub(b.last).Seconds() * rl.rate
	b.tokens = math.Min(rl.burst, b.tokens+delta)
	b.last = now
	if b.tokens >= 1 {
		b.tokens -= 1
		return true
	}
	return false
}
func getIP(r *http.Request) string {
	if x := r.Header.Get("X-Forwarded-For"); x != "" {
		return strings.TrimSpace(strings.Split(x, ",")[0])
	}
	host := strings.Split(r.RemoteAddr, ":")
	if len(host) > 0 {
		return host[0]
	}
	return r.RemoteAddr
}

// --------------- main ---------------
func main() {
	_ = os.MkdirAll(rendersDir, 0755)
	_ = os.MkdirAll(uploadsDir, 0755)

	// DB
	var err error
	db, err = sql.Open("sqlite", "file:app.db?cache=shared&mode=rwc")
	if err != nil {
		log.Fatal(err)
	}
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS renders(
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			text TEXT,
			format TEXT,
			color TEXT,
			bg TEXT,
			size_pt REAL,
			width_mm REAL,
			padding_mm REAL,
			dpi REAL,
			filename TEXT,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		);
	`); err != nil {
		log.Fatal(err)
	}

	// Font
	fontFamily = canvas.NewFontFamily("nastaliq")
	entries, _ := os.ReadDir("assets/fonts")
	var loaded bool
	for _, e := range entries {
		name := strings.ToLower(e.Name())
		if strings.HasSuffix(name, ".ttf") || strings.HasSuffix(name, ".otf") {
			path := filepath.Join("assets/fonts", e.Name())
			if err := fontFamily.LoadFontFile(path, canvas.FontRegular); err == nil {
				log.Printf("loaded font: %s", path)
				loaded = true
				break
			} else {
				log.Printf("font load failed: %s -> %v", path, err)
			}
		}
	}
	if !loaded {
		log.Printf("WARNING: No font found in assets/fonts")
	}

	r := chi.NewRouter()
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins: []string{"*"},
		AllowedMethods: []string{"GET", "POST", "OPTIONS"},
		AllowedHeaders: []string{"*"},
		MaxAge:         300,
	}))
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if !limiter.Allow(getIP(req)) {
				http.Error(w, "too many requests", http.StatusTooManyRequests)
				return
			}
			next.ServeHTTP(w, req)
		})
	})

	r.Get("/", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/web/index.html", http.StatusFound)
	})
	// Static web (embedded)
	r.Handle("/web/*", http.FileServer(http.FS(webFS)))
	// Media
	r.Handle("/media/*", http.StripPrefix("/media/", http.FileServer(http.Dir(storageDir))))

	r.Get("/api/health", func(w http.ResponseWriter, req *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"ok":true}`)
	})

	r.Post("/api/nastaliq", handleNastaliq)
	r.Get("/api/renders", handleListRenders)
	r.Post("/api/stylize", handleStylize)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	log.Printf("listening on :%s", port)
	log.Fatal(http.ListenAndServe(":"+port, r))
}

// --------------- handlers ---------------

func handleListRenders(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if s := r.URL.Query().Get("limit"); s != "" {
		if v, err := strconv.Atoi(s); err == nil && v > 0 && v <= 200 {
			limit = v
		}
	}
	rows, err := db.Query(`SELECT id,text,format,color,bg,size_pt,width_mm,padding_mm,dpi,filename,created_at FROM renders ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer rows.Close()
	var out []RenderRow
	for rows.Next() {
		var rr RenderRow
		var created string
		if err := rows.Scan(&rr.ID, &rr.Text, &rr.Format, &rr.Color, &rr.BG, &rr.SizePt, &rr.WidthMM, &rr.PaddingMM, &rr.DPI, &rr.Filename, &created); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		t, _ := time.Parse("2006-01-02 15:04:05", created)
		rr.CreatedAt = t
		rr.URL = fileURL(r, rr.Filename)
		rr.Filename = filepath.Base(rr.Filename)
		out = append(out, rr)
	}
	writeJSON(w, out)
}

func handleNastaliq(w http.ResponseWriter, r *http.Request) {
	var req RenderRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "bad json: "+err.Error(), http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(req.Text) == "" {
		http.Error(w, "text required", http.StatusBadRequest)
		return
	}
	if req.SizePt <= 0 {
		req.SizePt = 64
	}
	if req.Padding <= 0 {
		req.Padding = 12
	}
	if req.DPI <= 0 {
		req.DPI = 96
	}
	if req.Format == "" {
		req.Format = "png"
	}

	face := fontFamily.Face(req.SizePt, canvas.Black, canvas.FontRegular, canvas.FontNormal)

	var textObj *canvas.Text
	var contentW, contentH float64
	singleLine := !strings.Contains(req.Text, "\n")
	if req.WidthMM <= 0 && singleLine {
		textObj = canvas.NewTextLine(face, req.Text, canvas.Right)
		b := textObj.Bounds()
		contentW, contentH = b.W(), b.H()
	} else {
		boxW := req.WidthMM
		if boxW <= 0 {
			boxW = 200
		}
		textObj = canvas.NewTextBox(face, req.Text, boxW, 1000, canvas.Right, canvas.Top, nil)
		b := textObj.Bounds()
		contentW, contentH = b.W(), b.H()
	}

	canvasW := contentW + 2*req.Padding
	canvasH := contentH + 2*req.Padding
	c := canvas.New(canvasW, canvasH)
	ctx := canvas.NewContext(c)

	// background
	if strings.TrimSpace(req.BG) != "" {
		ctx.SetFillColor(parseHexRGB(req.BG))
		ctx.DrawPath(0, 0, canvas.Rectangle(canvasW, canvasH))
		ctx.Fill()
	}

	// text
	ctx.SetFillColor(parseHexRGB(req.Color))
	ctx.DrawText(canvasW-req.Padding, canvasH-req.Padding, textObj)

	// save
	now := time.Now().UTC()
	base := filepath.Join("renders", now.Format("20060102T150405")+"_"+strconv.FormatInt(now.UnixNano(), 10))

	var filename string
	switch strings.ToLower(req.Format) {
	case "svg":
		filename = base + ".svg"
	default:
		filename = base + ".png"
	}
	outPath := filepath.Join(storageDir, filename)
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	switch strings.ToLower(req.Format) {
	case "svg":
		if err := c.WriteFile(outPath, renderers.SVG()); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
	default:
		if err := c.WriteFile(outPath, renderers.PNG(canvas.DPI(req.DPI))); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
	}

	_, _ = db.Exec(`INSERT INTO renders(text,format,color,bg,size_pt,width_mm,padding_mm,dpi,filename) VALUES(?,?,?,?,?,?,?,?,?)`,
		req.Text, strings.ToLower(req.Format), req.Color, req.BG, req.SizePt, req.WidthMM, req.Padding, req.DPI, outPath,
	)

	writeJSON(w, map[string]any{
		"text":     req.Text,
		"format":   strings.ToLower(req.Format),
		"filename": filepath.Base(outPath),
		"url":      fileURL(r, outPath),
	})
}

func handleStylize(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(20 << 20); err != nil {
		http.Error(w, "bad form: "+err.Error(), 400)
		return
	}
	file, _, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "file required", 400)
		return
	}
	defer file.Close()
	levels := parseInt(r.FormValue("levels"), 6)
	threshold := parseInt(r.FormValue("threshold"), 40)

	img, _, err := image.Decode(file)
	if err != nil {
		http.Error(w, "decode: "+err.Error(), 400)
		return
	}
	out := cartoonize(img, levels, threshold)

	now := time.Now().UTC()
	filename := filepath.Join("uploads", now.Format("20060102T150405")+"_"+strconv.FormatInt(now.UnixNano(), 10)+"_cartoon.png")
	outPath := filepath.Join(storageDir, filename)
	if err := os.MkdirAll(filepath.Dir(outPath), 0755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	f, err := os.Create(outPath)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	defer f.Close()
	if err := png.Encode(f, out); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}

	writeJSON(w, map[string]any{"filename": filepath.Base(outPath), "url": fileURL(r, outPath)})
}

// --------------- helpers ---------------

func fileURL(r *http.Request, fullpath string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	base := scheme + "://" + r.Host
	rel := strings.TrimPrefix(fullpath, storageDir+"/")
	return base + "/media/" + rel
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func parseHexRGB(s string) color.RGBA {
	s = strings.TrimSpace(strings.ToLower(s))
	if s == "" {
		return color.RGBA{0, 0, 0, 255}
	}
	if strings.HasPrefix(s, "#") {
		s = s[1:]
	}
	var r, g, b uint8
	switch len(s) {
	case 3:
		r = dupeNibble(s[0])
		g = dupeNibble(s[1])
		b = dupeNibble(s[2])
	case 6:
		rr, _ := strconv.ParseUint(s[0:2], 16, 8)
		gg, _ := strconv.ParseUint(s[2:4], 16, 8)
		bb, _ := strconv.ParseUint(s[4:6], 16, 8)
		r, g, b = uint8(rr), uint8(gg), uint8(bb)
	default:
		return color.RGBA{0, 0, 0, 255}
	}
	return color.RGBA{r, g, b, 255}
}

func dupeNibble(c byte) uint8 {
	v, _ := strconv.ParseUint(string([]byte{c}), 16, 8)
	return uint8(v * 17)
}

func parseInt(s string, def int) int {
	if v, err := strconv.Atoi(strings.TrimSpace(s)); err == nil {
		return v
	}
	return def
}

// --- Cartoonize helpers (simple, CPU only) ---
func cartoonize(img image.Image, levels int, threshold int) image.Image {
	if levels < 2 {
		levels = 2
	}
	b := img.Bounds()
	rgba := image.NewRGBA(b)
	draw.Draw(rgba, b, img, b.Min, draw.Src)

	// Posterize
	step := 255 / (levels - 1)
	poster := image.NewRGBA(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			R, G, B, A := rgba.At(x, y).RGBA()
			r := int(uint8(R >> 8))
			g := int(uint8(G >> 8))
			bl := int(uint8(B >> 8))
			a := uint8(A >> 8)
			// map to nearest level
			rq := ((r * levels) / 256) * step
			gq := ((g * levels) / 256) * step
			bq := ((bl * levels) / 256) * step
			poster.Set(x, y, color.RGBA{uint8(rq), uint8(gq), uint8(bq), a})
		}
	}

	// Edges (Sobel)
	gray := toGray(rgba)
	edges := sobel(gray)

	// Composite edges over poster
	out := image.NewRGBA(b)
	draw.Draw(out, b, poster, b.Min, draw.Src)
	thr := uint8(threshold)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			_, _, _, a := out.At(x, y).RGBA()
			if edges.GrayAt(x, y).Y > thr {
				out.Set(x, y, color.RGBA{0, 0, 0, uint8(a >> 8)})
			}
		}
	}
	return out
}

func toGray(src *image.RGBA) *image.Gray {
	b := src.Bounds()
	g := image.NewGray(b)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			R, G, B, _ := src.At(x, y).RGBA()
			Y := uint8((299*(R>>8) + 587*(G>>8) + 114*(B>>8)) / 1000)
			g.SetGray(x, y, color.Gray{Y: Y})
		}
	}
	return g
}

func sobel(g *image.Gray) *image.Gray {
	b := g.Bounds()
	out := image.NewGray(b)
	kx := [3][3]int{{-1, 0, 1}, {-2, 0, 2}, {-1, 0, 1}}
	ky := [3][3]int{{-1, -2, -1}, {0, 0, 0}, {1, 2, 1}}
	for y := b.Min.Y + 1; y < b.Max.Y-1; y++ {
		for x := b.Min.X + 1; x < b.Max.X-1; x++ {
			var gx, gy int
			for j := -1; j <= 1; j++ {
				for i := -1; i <= 1; i++ {
					p := int(g.GrayAt(x+i, y+j).Y)
					gx += p * kx[j+1][i+1]
					gy += p * ky[j+1][i+1]
				}
			}
			mag := int(math.Sqrt(float64(gx*gx + gy*gy)))
			if mag > 255 {
				mag = 255
			}
			if mag < 0 {
				mag = 0
			}
			out.SetGray(x, y, color.Gray{Y: uint8(mag)})
		}
	}
	return out
}

// optional encoders (unused)
func encodePNG(w io.Writer, img image.Image) error { return png.Encode(w, img) }
func encodeJPG(w io.Writer, img image.Image, q int) error {
	if q <= 0 {
		q = 90
	}
	return jpeg.Encode(w, img, &jpeg.Options{Quality: q})
}
