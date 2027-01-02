# Framebuffer console

## 1. Problem

After a UEFI boot there is no VGA text mode. The firmware's graphics output
protocol leaves a linear framebuffer, and GRUB passes its address, pitch, size
and pixel layout. The display engine keeps scanning it out to HDMI, so no GPU
driver is needed. The resolution is whatever the firmware set, and cannot be
changed after boot services end.

## 2. Structure

The console logic in `vga.go` (cursor, scrolling) and the system calls used by
the editor work on an 80x25 array of 16-bit cells: character in the low byte,
VGA attribute in the high byte. That model stays. Only the place where cells
are stored changes:

```
vgaConsolePutChar  sysVgaWriteAt  vgaWriteLine (also from fault handlers)
            \            |            /
             screenSet(offset, cell)            src/screen.go
              /                     \
   text mode: 0xB8000        framebuffer: shadow array in RAM
                                      + draw the cell (src/fbcon.go)
```

- `screenGet` reads the shadow. Framebuffer memory is never read, because reads
  from write-combining or uncached memory are very slow.
- `screenSet` returns early if the cell already has that value. Scrolling goes
  through it too, so only cells that really change are drawn. Most of a shell
  screen is blank, which makes this much cheaper than moving 4-8 MiB of pixels.

User programs keep their 80x25 view and need no change.

## 3. Geometry

The font is 8x16, so the console is 640x400 pixels at scale 1. The largest
integer scale that fits is used, centred on the screen with a black border:

| Mode | Scale | Console |
|---|---|---|
| 1024x768 | 1 | 640x400 |
| 1280x800 | 2 | 1280x800 |
| 1920x1080 | 2 | 1280x800 |
| 2560x1440 | 3 | 1920x1200 |
| 3840x2160 | 5 | 3200x2000 |

Requirements: direct colour, 32 bits per pixel. Anything else is logged and the
kernel continues with VGA text, which then shows nothing on a UEFI machine but
still works under a BIOS.

## 4. Drawing

For each glyph row the eight pixels are expanded once into a small line buffer
in RAM (foreground or background colour, times scale), and the buffer is written
`scale` times with 64-bit stores. The 16 VGA colours are precomputed in the
framebuffer's pixel layout (positions and widths of red, green and blue come
from the boot information).

The framebuffer is mapped write-combining (see
[01](01_boot_and_platform.md), section 4).

**Cursor.** In text mode `sys_vga_set_cursor` programs the CRT controller, and
clearing the screen hides the cursor. The framebuffer version draws an
underline in the two lowest glyph rows of the cursor cell under the same rules.

## 5. Concurrency

`vgaLock` already serialises the console. `sys_vga_write_at` now takes it as
well. `vgaWriteLine` still takes no lock, because fault handlers use it; at
worst two CPUs draw over each other.

## 6. Font

Spleen 8x16 by Frederic Cambus, BSD 2-Clause. Code points 0x20-0x7E are
converted by a small script into a byte table in `src/font8x16.go`; other codes
are drawn as a hollow box.
