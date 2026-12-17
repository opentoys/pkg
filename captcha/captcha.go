// Package captcher implements a lightweight, font-free click CAPTCHA.
package captcha

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"math/big"
	mrand "math/rand"
	"sort"
	"strconv"
	"strings"
	"sync"
)

var alphas = []byte{100, 125, 150, 175, 200, 255}

type Captcher interface {
	// w,h: 120~2048; n <= 0 randomly selects 5~8 shapes; otherwise 1~12.
	Generator(token string, w, h, n int) (image []byte, order []byte, e error)
	Verify(token, result string) error
}

// Store must support concurrent use. Take atomically retrieves and deletes
// a challenge.
type Store interface {
	Set(key string, value []byte) error
	Get(key string) (value []byte, err error)
}

var (
	ErrCaptchaNotFound = errors.New("captcha not found")
	ErrCaptchaExpired  = errors.New("captcha expired")
	ErrInvalidResult   = errors.New("invalid captcha result")
	ErrCaptchaMismatch = errors.New("captcha mismatch")
	ErrBackgroundSize  = errors.New("background image is too small")
)

type ShapeType string

const (
	Circle   ShapeType = "circle"
	Rect     ShapeType = "rect"
	Triangle ShapeType = "triangle"
	Diamond  ShapeType = "diamond"
	Pentagon ShapeType = "pentagon"
	Hexagon  ShapeType = "hexagon"
	Star     ShapeType = "star"
	Ellipse  ShapeType = "ellipse"
)

type Shape struct {
	ID         int
	Type       ShapeType
	Color      color.RGBA
	X, Y, Size int
}

// ShapeRenderer callbacks must be deterministic, concurrency-safe and scale
// with Size. Draw is optional; Contains is required. Draw must match Contains
// and must only draw within the supplied shape's bounds.
type ShapeRenderer struct {
	Draw     func(img *image.RGBA, s Shape)
	Contains func(s Shape, x, y int) bool
}

type challenge struct {
	Shapes []Shape
	Order  []int
}

type Captcha struct {
	background image.Image
	store      Store
	shapeMu    sync.RWMutex
	shapes     map[ShapeType]ShapeRenderer
	Alpha      bool
}

var _ Captcher = (*Captcha)(nil)

// NewCaptcha accepts nil background (solid color) and nil store (sync.Map).
// The background is copied; the caller must not mutate it during construction.
func New(bg image.Image, store Store) *Captcha {
	if bg != nil {
		b := bg.Bounds()
		cp := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
		draw.Draw(cp, cp.Bounds(), bg, b.Min, draw.Src)
		bg = cp
	}
	c := &Captcha{background: bg, store: store, shapes: make(map[ShapeType]ShapeRenderer)}
	for _, t := range []ShapeType{Circle, Rect, Triangle, Diamond, Pentagon, Hexagon, Star, Ellipse} {
		c.shapes[t] = ShapeRenderer{Contains: builtinContains}
	}
	return c
}

func (c *Captcha) RegisterShape(name ShapeType, r ShapeRenderer) error {
	if strings.TrimSpace(string(name)) == "" || r.Contains == nil {
		return errors.New("shape name and Contains are required")
	}
	c.shapeMu.Lock()
	defer c.shapeMu.Unlock()
	if _, ok := c.shapes[name]; ok {
		return fmt.Errorf("shape already registered: %s", name)
	}
	c.shapes[name] = r
	return nil
}

func (c *Captcha) getShapes() map[ShapeType]ShapeRenderer {
	c.shapeMu.RLock()
	defer c.shapeMu.RUnlock()
	m := make(map[ShapeType]ShapeRenderer, len(c.shapes))
	for k, v := range c.shapes {
		m[k] = v
	}
	return m
}

func (c *Captcha) Generator(token string, w, h, n int) ([]byte, []byte, error) {
	if token == "" {
		return nil, nil, errors.New("empty token")
	}
	if w < 120 || h < 120 || w > 2048 || h > 2048 {
		return nil, nil, errors.New("width and height must be in 120..2048")
	}
	if n <= 0 {
		var err error
		n, err = randomInt(5, 8)
		if err != nil {
			return nil, nil, err
		}
	}
	if n > 12 {
		return nil, nil, errors.New("too many shapes, max is 12")
	}
	bg, err := c.cropBackground(w, h)
	if err != nil {
		return nil, nil, err
	}
	registered := c.getShapes()
	shapes, err := c.generateShapes(w, h, n, registered)
	if err != nil {
		return nil, nil, err
	}
	for _, s := range shapes {
		if c.Alpha {
			s.Color = rgbaWithAlpha(s.Color, alphas[mrand.Intn(6)])
		}
		drawShapeOver(bg, s, registered[s.Type])
	}
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	if err := shuffle(order); err != nil {
		return nil, nil, err
	}
	guide := renderOrderGuide(shapes, order, registered)
	mainBytes, err := encodePNG(bg)
	if err != nil {
		return nil, nil, err
	}
	orderBytes, err := encodePNG(guide)
	if err != nil {
		return nil, nil, err
	}

	data, err := json.Marshal(challenge{shapes, order})
	if err != nil {
		return nil, nil, err
	}
	if err = c.store.Set(token, data); err != nil {
		return nil, nil, fmt.Errorf("save captcha: %w", err)
	}
	return mainBytes, orderBytes, nil
}

// Verify consumes the challenge even if the answer is incorrect.
// Result coordinates are original image pixels: "30,80|120,150|80,260".
func (c *Captcha) Verify(token, result string) error {
	if token == "" {
		return ErrCaptchaNotFound
	}
	data, err := c.store.Get(token)
	if err != nil {
		return fmt.Errorf("take captcha: %w", err)
	}
	if len(data) == 0 {
		return ErrCaptchaNotFound
	}
	var ch challenge
	if err = json.Unmarshal(data, &ch); err != nil {
		return fmt.Errorf("decode captcha: %w", err)
	}
	if len(ch.Order) == 0 || len(ch.Order) > 12 || len(ch.Order) != len(ch.Shapes) {
		return ErrInvalidResult
	}
	if len(result) == 0 || len(result) > len(ch.Order)*32 {
		return ErrInvalidResult
	}
	points, err := parseResult(result)
	if err != nil {
		return err
	}
	if len(points) != len(ch.Order) {
		return ErrCaptchaMismatch
	}
	registered := c.getShapes()
	seen := make(map[int]bool, len(ch.Order))
	for i, p := range points {
		id := ch.Order[i]
		if id < 0 || id >= len(ch.Shapes) || seen[id] {
			return ErrInvalidResult
		}
		seen[id] = true
		s := ch.Shapes[id]
		r, ok := registered[s.Type]
		if !ok {
			return fmt.Errorf("unregistered shape: %s", s.Type)
		}
		if !inBounds(s, p.X, p.Y) || !r.Contains(s, p.X, p.Y) {
			return ErrCaptchaMismatch
		}
	}
	return nil
}

func (c *Captcha) cropBackground(w, h int) (*image.RGBA, error) {
	if c.background == nil {
		dst := image.NewRGBA(image.Rect(0, 0, w, h))
		draw.Draw(dst, dst.Bounds(), image.NewUniform(color.RGBA{245, 245, 245, 255}), image.Point{}, draw.Src)
		return dst, nil
	}
	b := c.background.Bounds()
	if b.Dx() < w || b.Dy() < h {
		return nil, fmt.Errorf("%w: need %dx%d, got %dx%d", ErrBackgroundSize, w, h, b.Dx(), b.Dy())
	}
	x, err := randomInt(0, b.Dx()-w)
	if err != nil {
		return nil, err
	}
	y, err := randomInt(0, b.Dy()-h)
	if err != nil {
		return nil, err
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(dst, dst.Bounds(), c.background, b.Min.Add(image.Pt(x, y)), draw.Src)
	return dst, nil
}

// Randomized grid placement guarantees non-overlap even at 120x120 with 12 shapes.
func (c *Captcha) generateShapes(w, h, n int, registered map[ShapeType]ShapeRenderer) ([]Shape, error) {
	palette := []color.RGBA{{231, 76, 60, 255}, {52, 152, 219, 255}, {46, 204, 113, 255}, {241, 196, 15, 255}, {155, 89, 182, 255}, {230, 126, 34, 255}, {26, 188, 156, 255}, {52, 73, 94, 255}, {233, 30, 99, 255}, {121, 85, 72, 255}, {63, 81, 181, 255}, {0, 150, 136, 255}}
	types := make([]ShapeType, 0, len(registered))
	for t := range registered {
		types = append(types, t)
	}
	sort.Slice(types, func(i, j int) bool { return types[i] < types[j] })
	if len(types) == 0 {
		return nil, errors.New("no shapes registered")
	}
	if err := shuffle(palette); err != nil {
		return nil, err
	}
	if err := shuffle(types); err != nil {
		return nil, err
	}
	// Choose a grid that maximizes the smallest cell dimension.
	cols, rows, best := 1, n, 0
	for k := 1; k <= n; k++ {
		r := (n + k - 1) / k
		v := min(w/k, h/r)
		if v > best {
			cols, rows, best = k, r, v
		}
	}
	cells := make([]int, cols*rows)
	for i := range cells {
		cells[i] = i
	}
	if err := shuffle(cells); err != nil {
		return nil, err
	}
	shapes := make([]Shape, n)
	for i := range shapes {
		cell := cells[i]
		col, row := cell%cols, cell/cols
		left, right := col*w/cols, (col+1)*w/cols
		top, bottom := row*h/rows, (row+1)*h/rows
		maxSize := min(48, min(right-left, bottom-top)-8)
		minSize := max(16, maxSize*2/3)
		size, err := randomInt(minSize, maxSize)
		if err != nil {
			return nil, err
		}
		x, err := randomInt(left+4, right-size-4)
		if err != nil {
			return nil, err
		}
		y, err := randomInt(top+4, bottom-size-4)
		if err != nil {
			return nil, err
		}
		shapes[i] = Shape{
			ID: i, X: x, Y: y, Size: size,
			Type:  types[i%len(types)],
			Color: palette[i],
		}
	}
	return shapes, nil
}

// rgbaWithAlpha returns a premultiplied color.RGBA with the requested alpha.
// color.RGBA stores premultiplied channel values, so RGB must be scaled too.
func rgbaWithAlpha(c color.RGBA, a uint8) color.RGBA {
	return color.RGBA{
		R: uint8(uint16(c.R) * uint16(a) / 255),
		G: uint8(uint16(c.G) * uint16(a) / 255),
		B: uint8(uint16(c.B) * uint16(a) / 255),
		A: a,
	}
}

// drawShapeOver draws one shape to a transparent layer, then alpha-composites
// that layer over the background. This preserves the original background.
func drawShapeOver(dst *image.RGBA, s Shape, r ShapeRenderer) {
	bounds := image.Rect(s.X, s.Y, s.X+s.Size, s.Y+s.Size)
	layer := image.NewRGBA(bounds)
	drawShape(layer, s, r)
	draw.Draw(dst, bounds, layer, bounds.Min, draw.Over)
}

func inBounds(s Shape, x, y int) bool {
	return s.Size > 0 && x >= s.X && y >= s.Y && x < s.X+s.Size && y < s.Y+s.Size
}

func drawShape(img *image.RGBA, s Shape, r ShapeRenderer) {
	if r.Draw != nil { // Restrict custom drawing to the shape rectangle.
		clipped := img.SubImage(image.Rect(s.X, s.Y, s.X+s.Size, s.Y+s.Size)).(*image.RGBA)
		r.Draw(clipped, s)
		return
	}
	for y := s.Y; y < s.Y+s.Size; y++ {
		for x := s.X; x < s.X+s.Size; x++ {
			if r.Contains(s, x, y) {
				img.SetRGBA(x, y, s.Color)
			}
		}
	}
}
func builtinContains(s Shape, x, y int) bool {
	if !inBounds(s, x, y) {
		return false
	}
	// Normalize pixel centers to [-1,1] for scale-independent geometry.
	dx := 2*(float64(x-s.X)+0.5)/float64(s.Size) - 1
	dy := 2*(float64(y-s.Y)+0.5)/float64(s.Size) - 1
	switch s.Type {
	case Circle:
		return dx*dx+dy*dy <= 1
	case Rect:
		return true
	case Triangle:
		return math.Abs(dx) <= (dy+1)/2
	case Diamond:
		return math.Abs(dx)+math.Abs(dy) <= 1
	case Pentagon:
		return pointInPolygon(dx, dy, pentagonPoints)
	case Hexagon:
		return pointInPolygon(dx, dy, hexagonPoints)
	case Star:
		return pointInPolygon(dx, dy, starPoints)
	case Ellipse:
		return dx*dx+dy*dy/(0.64*0.64) <= 1
	}
	return false
}

var (
	pentagonPoints = polygonPoints(5, false)
	hexagonPoints  = polygonPoints(6, false)
	starPoints     = polygonPoints(5, true)
)

func polygonPoints(sides int, star bool) [][2]float64 {
	n := sides
	if star {
		n *= 2
	}
	p := make([][2]float64, n)
	for i := range p {
		r := 1.0
		if star && i%2 == 1 {
			r = 0.42
		}
		a := -math.Pi/2 + float64(i)*2*math.Pi/float64(n)
		p[i] = [2]float64{r * math.Cos(a), r * math.Sin(a)}
	}
	return p
}
func pointInPolygon(x, y float64, p [][2]float64) bool {
	inside := false
	for i, j := 0, len(p)-1; i < len(p); j, i = i, i+1 {
		a, b := p[i], p[j]
		if (a[1] > y) != (b[1] > y) && x < (b[0]-a[0])*(y-a[1])/(b[1]-a[1])+a[0] {
			inside = !inside
		}
	}
	return inside
}

// Compact transparent PNG: 28px icons, 4px gap, 1px margin.
func renderOrderGuide(shapes []Shape, order []int, registered map[ShapeType]ShapeRenderer) *image.RGBA {
	const icon, gap, margin = 28, 4, 1
	if len(order) == 0 {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	img := image.NewRGBA(image.Rect(0, 0, 2*margin+len(order)*icon+(len(order)-1)*gap, 2*margin+icon))
	for i, id := range order {
		s := shapes[id]
		s.X = margin + i*(icon+gap)
		s.Y = margin
		s.Size = icon
		drawShape(img, s, registered[s.Type])
	}
	return img
}

type Point struct{ X, Y int }

func parseResult(result string) ([]Point, error) {
	parts := strings.Split(result, "|")
	points := make([]Point, 0, len(parts))
	for _, p := range parts {
		xy := strings.Split(p, ",")
		if len(xy) != 2 {
			return nil, ErrInvalidResult
		}
		x, e := strconv.Atoi(strings.TrimSpace(xy[0]))
		if e != nil {
			return nil, ErrInvalidResult
		}
		y, e := strconv.Atoi(strings.TrimSpace(xy[1]))
		if e != nil {
			return nil, ErrInvalidResult
		}
		points = append(points, Point{x, y})
	}
	return points, nil
}
func randomInt(lo, hi int) (int, error) {
	if hi < lo {
		return 0, errors.New("invalid random range")
	}
	v, e := rand.Int(rand.Reader, big.NewInt(int64(hi-lo+1)))
	if e != nil {
		return 0, e
	}
	return lo + int(v.Int64()), nil
}
func shuffle[T any](a []T) error {
	for i := len(a) - 1; i > 0; i-- {
		j, e := randomInt(0, i)
		if e != nil {
			return e
		}
		a[i], a[j] = a[j], a[i]
	}
	return nil
}
func encodePNG(img image.Image) ([]byte, error) {
	var b bytes.Buffer
	if e := png.Encode(&b, img); e != nil {
		return nil, e
	}
	return b.Bytes(), nil
}
