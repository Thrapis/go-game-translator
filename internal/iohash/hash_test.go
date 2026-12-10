package iohash

import (
	"fmt"
	"testing"
)

func TestSum(t *testing.T) {
	for input, want := range map[string]string{
		"":    "af1349b9f5f9a1a6a0404dea36dcc9499bcb25c9",
		"abc": "6437b3ac38465133ffb63b75273a8db548c55846",
	} {
		if got := fmt.Sprintf("%x", Sum([]byte(input))); got != want {
			t.Fatalf("Sum(%q) = %s; want %s", input, got, want)
		}
	}
}
