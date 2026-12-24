package media

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSafeFilename(t *testing.T) {
	assert.Equal(t, "a.png", SafeFilename(" a.png "))
	assert.Equal(t, "a__b_c_.png", SafeFilename("a\r\nb/c\".png"))
	assert.Equal(t, "x_y_z", SafeFilename("x\\y;z"))
	assert.Equal(t, "", SafeFilename(" .. "))
	assert.Equal(t, "", SafeFilename("\r\n\t"))
	assert.Equal(t, "", SafeFilename("."))
	assert.Equal(t, "O_Brien.png", SafeFilename("O'Brien.png"))
	assert.Equal(t, "a_b", SafeFilename("a\u0085b"))
	assert.Equal(t, "img_1.png", SafeFilename("img\x001.png"))
	long := SafeFilename(strings.Repeat("x", 130))
	assert.Len(t, []rune(long), 120)
	unicode := SafeFilename(strings.Repeat("é", 130))
	assert.Len(t, []rune(unicode), 120)
}
