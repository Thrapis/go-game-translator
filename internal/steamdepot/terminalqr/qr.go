// Package terminalqr renders Steam Guard challenges in a terminal.
package terminalqr

import (
	"errors"
	"fmt"
	"io"
	"strings"
)

// Steam sign-in URLs fit a QR version 4-L symbol: one block of 80 data
// codewords and 20 error correction codewords, with no block interleaving.
const steamQRSize = 33

// Show displays the QR code for a Steam Guard challenge.
func Show(out io.Writer, challenge string) error {
	code, err := steamQR(challenge)
	if err != nil {
		return err
	}
	dark := func(x, y int) bool {
		return x >= 0 && y >= 0 && x < steamQRSize && y < steamQRSize && code[y][x]
	}
	const quietZone = 4
	var frame strings.Builder
	frame.WriteString("\nScan with the Steam mobile app and approve the sign-in. Waiting for Steam Guard…\n")
	for y := -quietZone; y < steamQRSize+quietZone; y += 2 {
		frame.WriteString("\x1b[30;107m")
		for x := -quietZone; x < steamQRSize+quietZone; x++ {
			top, bottom := dark(x, y), dark(x, y+1)
			switch {
			case top && bottom:
				frame.WriteRune('█')
			case top:
				frame.WriteRune('▀')
			case bottom:
				frame.WriteRune('▄')
			default:
				frame.WriteByte(' ')
			}
		}
		frame.WriteString("\x1b[0m\n")
	}
	_, err = fmt.Fprint(out, frame.String())
	return err
}

func steamQR(text string) ([steamQRSize][steamQRSize]bool, error) {
	var matrix, reserved [steamQRSize][steamQRSize]bool
	if len(text) > 78 {
		return matrix, errors.New("Steam sign-in URL is too long to display as a terminal QR code")
	}
	set := func(x, y int, dark bool) {
		if x >= 0 && x < steamQRSize && y >= 0 && y < steamQRSize {
			matrix[y][x], reserved[y][x] = dark, true
		}
	}
	for i := 8; i < steamQRSize-8; i++ {
		set(i, 6, i%2 == 0)
		set(6, i, i%2 == 0)
	}
	for _, center := range [][2]int{{3, 3}, {steamQRSize - 4, 3}, {3, steamQRSize - 4}} {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				ring := max(dx, -dx, dy, -dy)
				set(center[0]+dx, center[1]+dy, ring != 2 && ring != 4)
			}
		}
	}
	for dy := -2; dy <= 2; dy++ {
		for dx := -2; dx <= 2; dx++ {
			set(26+dx, 26+dy, max(dx, -dx, dy, -dy) != 1)
		}
	}
	// BCH-encoded, masked format value for error correction L and mask 0.
	const format = 0x77c4
	bit := func(i int) bool { return (format>>i)&1 != 0 }
	for i := range 6 {
		set(8, i, bit(i))
	}
	set(8, 7, bit(6))
	set(8, 8, bit(7))
	set(7, 8, bit(8))
	for i := 9; i < 15; i++ {
		set(14-i, 8, bit(i))
	}
	for i := range 8 {
		set(steamQRSize-1-i, 8, bit(i))
	}
	for i := 8; i < 15; i++ {
		set(8, steamQRSize-15+i, bit(i))
	}
	set(8, steamQRSize-8, true)

	words := qrCodewords(text)
	index, upward := 0, true
	for right := steamQRSize - 1; right >= 1; right -= 2 {
		if right == 6 {
			right-- // timing column
		}
		for row := range steamQRSize {
			y := row
			if upward {
				y = steamQRSize - 1 - row
			}
			for x := right; x >= right-1; x-- {
				if reserved[y][x] {
					continue
				}
				dark := index < len(words)*8 && (words[index/8]>>uint(7-index%8))&1 != 0
				matrix[y][x] = dark != ((x+y)%2 == 0)
				index++
			}
		}
		upward = !upward
	}
	return matrix, nil
}

func qrCodewords(text string) [100]byte {
	const dataWords = 80
	var words [100]byte
	// Byte mode (four bits) followed by the eight-bit payload length.
	words[0] = 0x40 | byte(len(text)>>4)
	words[1] = byte(len(text) << 4)
	for i := range len(text) {
		words[i+1] |= text[i] >> 4
		words[i+2] = text[i] << 4
	}
	pads := [2]byte{0xec, 0x11}
	for i := len(text) + 2; i < dataWords; i++ {
		words[i] = pads[(i-len(text)-2)%2]
	}

	// Reed-Solomon generator with roots α^0 through α^19, and its remainder.
	var generator [21]byte
	generator[0] = 1
	root := byte(1)
	for degree := range 20 {
		for j := degree + 1; j > 0; j-- {
			generator[j] ^= qrMultiply(generator[j-1], root)
		}
		root = qrMultiply(root, 2)
	}
	remainder := words[dataWords:]
	for _, value := range words[:dataWords] {
		factor := value ^ remainder[0]
		copy(remainder, remainder[1:])
		remainder[len(remainder)-1] = 0
		for i := range remainder {
			remainder[i] ^= qrMultiply(generator[i+1], factor)
		}
	}
	return words
}

func qrMultiply(a, b byte) byte {
	var product byte
	for b != 0 {
		if b&1 != 0 {
			product ^= a
		}
		high := a&0x80 != 0
		a <<= 1
		if high {
			a ^= 0x1d // QR field polynomial x⁸+x⁴+x³+x²+1
		}
		b >>= 1
	}
	return product
}
