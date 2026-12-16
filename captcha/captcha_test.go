package captcha

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"
)

func TestXxx(t *testing.T) {
	i, _ := loadImage("bg.png")
	cap := New(i, NewStore(2*time.Minute))

	image, order, e := cap.Generator("1224", 240, 120, 4)
	if e != nil {
		t.Fatal(e)
	}
	os.WriteFile("image.png", image, os.ModePerm)
	os.WriteFile("order.png", order, os.ModePerm)
}

func loadImage(path string) (i image.Image, e error) {
	f, e := os.Open(path)
	if e != nil {
		return
	}
	return png.Decode(f)
}
