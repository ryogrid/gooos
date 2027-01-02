// src/vga.go -- VGA text-mode console with cursor and scrolling.
//
// Provides a scrollable console for user output. Characters are written
// at the current cursor position; newlines advance to the next row.
// When the cursor reaches the bottom of the screen, all rows shift up
// and the last row is cleared.

package main

// vgaLock protects the cursor and the scrolling screen for SMP safety:
// user programs print from every CPU at once. Lock ordering rank 4.
var vgaLock Spinlock

// VGA console state.
var (
	vgaCursorRow int // current cursor row (0-24)
	vgaCursorCol int // current cursor column (0-79)
)

// vgaConsolePutChar writes a single character at the cursor position
// and advances the cursor. Handles newline, carriage return, and backspace.
func vgaConsolePutChar(c byte) {
	flags := vgaLock.Acquire()
	vgaConsolePutCharLocked(c)
	vgaLock.Release(flags)
}

// vgaConsolePutCharLocked is vgaConsolePutChar with vgaLock held. Another
// CPU moving the cursor between the bounds check and the store would send
// the offset past the screen, which is an index panic.
func vgaConsolePutCharLocked(c byte) {
	switch c {
	case '\n':
		vgaCursorCol = 0
		vgaCursorRow++
		if vgaCursorRow >= vgaHeight {
			vgaConsoleScroll()
			vgaCursorRow = vgaHeight - 1
		}
	case '\r':
		vgaCursorCol = 0
	case '\b':
		if vgaCursorCol > 0 {
			vgaCursorCol--
			screenSet(vgaCursorRow*vgaWidth+vgaCursorCol, ' '|colorAttr)
		}
	default:
		if vgaCursorCol >= vgaWidth {
			vgaCursorCol = 0
			vgaCursorRow++
			if vgaCursorRow >= vgaHeight {
				vgaConsoleScroll()
				vgaCursorRow = vgaHeight - 1
			}
		}
		screenSet(vgaCursorRow*vgaWidth+vgaCursorCol, uint16(c)|colorAttr)
		vgaCursorCol++
	}
}

// vgaConsoleScroll shifts all VGA rows up by one. Row 0 is lost and
// the last row (24) is cleared to spaces.
func vgaConsoleScroll() {
	// Shift rows 1..24 up to 0..23.
	lastRow := (vgaHeight - 1) * vgaWidth
	for i := 0; i < lastRow; i++ {
		screenSet(i, screenGet(i+vgaWidth))
	}
	// Clear the last row.
	for i := lastRow; i < vgaCells; i++ {
		screenSet(i, ' '|colorAttr)
	}
}

// vgaConsolePrint writes a string to the VGA console at the current
// cursor position.
func vgaConsolePrint(s string) {
	for i := 0; i < len(s); i++ {
		vgaConsolePutChar(s[i])
	}
}

// vgaConsoleClear fills the entire VGA text buffer with spaces and
// resets the cursor to the top-left corner. Also hides the
// visible cursor — set-cursor is opt-in via sys_vga_set_cursor,
// so TUI programs (like the editor) that enabled it leave the
// screen clean for the shell on exit.
func vgaConsoleClear() {
	flags := vgaLock.Acquire()
	bootLogOnScreen = false
	vgaClear()
	vgaCursorRow = 0
	vgaCursorCol = 0
	screenCursor(-1)
	vgaLock.Release(flags)
}
