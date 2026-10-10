package auth

import (
	"bytes"
	"crypto/rand"
	"image"
	"image/color"
	"image/png"
	"math/big"
	"strings"
	"sync"
	"time"
)

const captchaAlphabet = "ACDEFGHJKLMNPQRTUVWXY34679"

var glyphs = map[rune][5]string{
	'A': {" ### ", "#   #", "#####", "#   #", "#   #"},
	'C': {" ####", "#    ", "#    ", "#    ", " ####"},
	'D': {"#### ", "#   #", "#   #", "#   #", "#### "},
	'E': {"#####", "#    ", "#### ", "#    ", "#####"},
	'F': {"#####", "#    ", "#### ", "#    ", "#    "},
	'G': {" ####", "#    ", "#  ##", "#   #", " ### "},
	'H': {"#   #", "#   #", "#####", "#   #", "#   #"},
	'J': {"  ###", "    #", "    #", "#   #", " ### "},
	'K': {"#   #", "#  # ", "###  ", "#  # ", "#   #"},
	'L': {"#    ", "#    ", "#    ", "#    ", "#####"},
	'M': {"#   #", "## ##", "# # #", "#   #", "#   #"},
	'N': {"#   #", "##  #", "# # #", "#  ##", "#   #"},
	'P': {"#### ", "#   #", "#### ", "#    ", "#    "},
	'Q': {" ### ", "#   #", "# # #", "#  # ", " ## #"},
	'R': {"#### ", "#   #", "#### ", "#  # ", "#   #"},
	'T': {"#####", "  #  ", "  #  ", "  #  ", "  #  "},
	'U': {"#   #", "#   #", "#   #", "#   #", " ### "},
	'V': {"#   #", "#   #", "#   #", " # # ", "  #  "},
	'W': {"#   #", "#   #", "# # #", "## ##", "#   #"},
	'X': {"#   #", " # # ", "  #  ", " # # ", "#   #"},
	'Y': {"#   #", " # # ", "  #  ", "  #  ", "  #  "},
	'3': {"#### ", "    #", " ### ", "    #", "#### "},
	'4': {"#   #", "#   #", "#####", "    #", "    #"},
	'6': {" ####", "#    ", "#####", "#   #", "#####"},
	'7': {"#####", "    #", "   # ", "  #  ", " #   "},
	'9': {"#####", "#   #", "#####", "    #", "#####"},
}

type captchaEntry struct {
	code      string
	expiresAt time.Time
	attempts  int
}

type CaptchaStore struct {
	mu      sync.Mutex
	entries map[string]captchaEntry
	ttl     time.Duration
	length  int
	now     func() time.Time
}

func NewCaptchaStore(length int, ttl time.Duration) *CaptchaStore {
	if length < 4 {
		length = 4
	}
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return &CaptchaStore{
		entries: map[string]captchaEntry{},
		ttl:     ttl,
		length:  length,
		now:     time.Now,
	}
}

func (s *CaptchaStore) Issue() (id string, code string, png []byte, err error) {
	id, err = randomString(24)
	if err != nil {
		return "", "", nil, err
	}
	code, err = randomCode(s.length)
	if err != nil {
		return "", "", nil, err
	}
	image, err := Render(code)
	if err != nil {
		return "", "", nil, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	s.entries[id] = captchaEntry{code: code, expiresAt: s.now().Add(s.ttl)}
	return id, code, image, nil
}

func (s *CaptchaStore) Verify(id, answer string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()

	entry, ok := s.entries[id]
	if !ok {
		return false
	}
	entry.attempts++
	if entry.attempts >= 3 || s.now().After(entry.expiresAt) {
		delete(s.entries, id)
		if s.now().After(entry.expiresAt) {
			return false
		}
	} else {
		s.entries[id] = entry
	}
	if !strings.EqualFold(strings.TrimSpace(answer), entry.code) {
		return false
	}
	delete(s.entries, id)
	return true
}

func (s *CaptchaStore) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked()
	return len(s.entries)
}

func (s *CaptchaStore) pruneLocked() {
	now := s.now()
	for key, entry := range s.entries {
		if now.After(entry.expiresAt) {
			delete(s.entries, key)
		}
	}
}

func Render(code string) ([]byte, error) {
	const (
		scale      = 6
		glyphWidth = 5
		glyphRows  = 5
		padding    = 10
		gap        = 6
	)
	width := padding*2 + len(code)*(glyphWidth*scale) + (len(code)-1)*gap
	height := padding*2 + glyphRows*scale
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))

	background := color.RGBA{R: 18, G: 32, B: 39, A: 255}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.Set(x, y, background)
		}
	}
	for index := 0; index < width*height/28; index++ {
		x, err := randomInt(width)
		if err != nil {
			return nil, err
		}
		y, err := randomInt(height)
		if err != nil {
			return nil, err
		}
		canvas.Set(x, y, color.RGBA{R: 70, G: 95, B: 100, A: 255})
	}

	palette := []color.RGBA{
		{R: 212, G: 187, B: 132, A: 255},
		{R: 168, G: 208, B: 190, A: 255},
		{R: 226, G: 208, B: 170, A: 255},
	}
	cursor := padding
	for position, symbol := range code {
		rows, ok := glyphs[symbol]
		if !ok {
			rows = glyphs['X']
		}
		ink := palette[position%len(palette)]
		jitter, err := randomInt(3)
		if err != nil {
			return nil, err
		}
		for row := 0; row < glyphRows; row++ {
			for column := 0; column < glyphWidth; column++ {
				if column >= len(rows[row]) || rows[row][column] != '#' {
					continue
				}
				for dy := 0; dy < scale; dy++ {
					for dx := 0; dx < scale; dx++ {
						x := cursor + column*scale + dx
						y := padding + row*scale + dy + jitter - 1
						if x >= 0 && x < width && y >= 0 && y < height {
							canvas.Set(x, y, ink)
						}
					}
				}
			}
		}
		cursor += glyphWidth*scale + gap
	}

	for index := 0; index < 3; index++ {
		offset, err := randomInt(height)
		if err != nil {
			return nil, err
		}
		for x := 0; x < width; x++ {
			y := offset + int(float64(scale)*1.5*sineApprox(float64(x)/float64(width)*6.28))
			if y >= 0 && y < height {
				canvas.Set(x, y, color.RGBA{R: 140, G: 160, B: 150, A: 200})
			}
		}
	}

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, canvas); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func sineApprox(x float64) float64 {
	for x > 3.14159 {
		x -= 6.28318
	}
	for x < -3.14159 {
		x += 6.28318
	}
	x2 := x * x
	return x * (1 - x2/6 + x2*x2/120)
}

func randomCode(length int) (string, error) {
	builder := strings.Builder{}
	for index := 0; index < length; index++ {
		position, err := randomInt(len(captchaAlphabet))
		if err != nil {
			return "", err
		}
		builder.WriteByte(captchaAlphabet[position])
	}
	return builder.String(), nil
}

func randomInt(limit int) (int, error) {
	if limit <= 0 {
		return 0, nil
	}
	value, err := rand.Int(rand.Reader, big.NewInt(int64(limit)))
	if err != nil {
		return 0, err
	}
	return int(value.Int64()), nil
}

func randomString(length int) (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyz0123456789"
	builder := strings.Builder{}
	for index := 0; index < length; index++ {
		position, err := randomInt(len(alphabet))
		if err != nil {
			return "", err
		}
		builder.WriteByte(alphabet[position])
	}
	return builder.String(), nil
}
