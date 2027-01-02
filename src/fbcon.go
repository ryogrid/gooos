// src/fbcon.go -- Draws console cells into a linear framebuffer.
//
// The framebuffer is the one the firmware set up; GRUB passes its
// address and layout (bootinfo.go). It is mapped write-combining and
// never read.
//
// Design: impldoc/real_machine/02_framebuffer_console.md.

package main

import "unsafe"

const (
	fbGlyphWidth = 8
	fbMaxScale   = 8
)

var (
	fbActive bool

	fbBase      uintptr // address of the top-left console pixel
	fbPitch     uintptr // bytes per pixel row
	fbScale     int
	fbPalette   [16]uint32 // VGA colours in the framebuffer's layout
	fbCursorOff = -1       // cell with the cursor, or -1
)

// vgaRGB is the standard 16-colour text palette.
var vgaRGB = [16]uint32{
	0x000000, 0x0000AA, 0x00AA00, 0x00AAAA, 0xAA0000, 0xAA00AA, 0xAA5500, 0xAAAAAA,
	0x555555, 0x5555FF, 0x55FF55, 0x55FFFF, 0xFF5555, 0xFF55FF, 0xFFFF55, 0xFFFFFF,
}

// fbInit maps the framebuffer, clears it, and turns drawing on. Without
// a usable one the console stays in VGA text memory.
func fbInit() {
	f := &bootFB
	if f.Addr == 0 || f.Type != 1 || f.Bpp != 32 {
		return
	}
	width, height := int(f.Width), int(f.Height)
	scale := width / (vgaWidth * fbGlyphWidth)
	if s := height / (vgaHeight * fontHeight); s < scale {
		scale = s
	}
	if scale < 1 {
		return
	}
	if scale > fbMaxScale {
		scale = fbMaxScale
	}
	for i, rgb := range vgaRGB {
		fbPalette[i] = fbChannel(rgb>>16, f.RedPos, f.RedSize) |
			fbChannel(rgb>>8, f.GreenPos, f.GreenSize) |
			fbChannel(rgb, f.BluePos, f.BlueSize)
	}

	size := uintptr(f.Pitch) * uintptr(f.Height)
	base := mmioMap(f.Addr, size, mmioWriteComb)
	if base == 0 {
		return
	}
	for off := uintptr(0); off+8 <= size; off += 8 {
		*(*uint64)(unsafe.Pointer(base + off)) = 0
	}
	for i := range screenCells {
		screenCells[i] = ' ' | colorAttr
	}

	left := (width - vgaWidth*fbGlyphWidth*scale) / 2 &^ 1 // 8-byte aligned
	top := (height - vgaHeight*fontHeight*scale) / 2
	fbPitch = uintptr(f.Pitch)
	fbBase = base + uintptr(top)*fbPitch + uintptr(left)*4
	fbScale = scale
	fbActive = true
}

// fbChannel places an 8-bit colour value into a field of the pixel.
func fbChannel(v uint32, pos, size uint8) uint32 {
	v &= 0xFF
	if size < 8 {
		v >>= 8 - size
	}
	return v << pos
}

// fbDrawCell draws cell offset from the shadow array.
//
//go:nosplit
func fbDrawCell(offset int) {
	cell := screenCells[offset]
	fg := fbPalette[(cell>>8)&0x0F]
	bg := fbPalette[(cell>>12)&0x0F]
	glyph := int(cell&0xFF) - fontFirst
	if glyph < 0 || glyph >= fontGlyphs {
		glyph = fontGlyphs - 1
		if cell&0xFF == 0 {
			glyph = 0 // NUL is blank, as in text mode
		}
	}
	bits := uintptr(unsafe.Pointer(&font8x16[0])) + uintptr(glyph*fontHeight)

	scale := fbScale
	pixels := fbGlyphWidth * scale
	dst := fbBase +
		uintptr(offset/vgaWidth*fontHeight*scale)*fbPitch +
		uintptr(offset%vgaWidth*pixels)*4

	for y := 0; y < fontHeight; y++ {
		row := *(*byte)(unsafe.Pointer(bits + uintptr(y)))
		if offset == fbCursorOff && y >= fontHeight-2 {
			row = 0xFF
		}
		for repeat := 0; repeat < scale; repeat++ {
			p := dst
			mask, n := byte(0x80), 0
			for x := 0; x < pixels; x += 2 {
				// Two pixels at a time.
				a, b := bg, bg
				if row&mask != 0 {
					a = fg
				}
				if n++; n == scale {
					n, mask = 0, mask>>1
				}
				if row&mask != 0 {
					b = fg
				}
				if n++; n == scale {
					n, mask = 0, mask>>1
				}
				*(*uint64)(unsafe.Pointer(p)) = uint64(a) | uint64(b)<<32
				p += 8
			}
			dst += fbPitch
		}
	}
}

// fbSetCursor moves the underline cursor; a negative offset hides it.
func fbSetCursor(offset int) {
	old := fbCursorOff
	fbCursorOff = offset
	if old >= 0 {
		fbDrawCell(old)
	}
	if offset >= 0 {
		fbDrawCell(offset)
	}
}
