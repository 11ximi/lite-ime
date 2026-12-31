package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func renderSVG(svgPath string, size int) ([]byte, error) {
	cmd := exec.Command("rsvg-convert", "-w", fmt.Sprint(size), "-h", fmt.Sprint(size), svgPath)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("rsvg-convert %s (%dpx): %w", svgPath, size, err)
	}
	return out, nil
}

func buildICO(sizes []int, pngs [][]byte) []byte {
	var out bytes.Buffer
	_ = binary.Write(&out, binary.LittleEndian, uint16(0))
	_ = binary.Write(&out, binary.LittleEndian, uint16(1))
	_ = binary.Write(&out, binary.LittleEndian, uint16(len(sizes)))

	offset := uint32(6 + 16*len(sizes))
	for i, sz := range sizes {
		dim := byte(sz)
		if sz >= 256 {
			dim = 0
		}
		out.WriteByte(dim)
		out.WriteByte(dim)
		out.WriteByte(0)
		out.WriteByte(0)
		_ = binary.Write(&out, binary.LittleEndian, uint16(1))
		_ = binary.Write(&out, binary.LittleEndian, uint16(32))
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(pngs[i])))
		_ = binary.Write(&out, binary.LittleEndian, offset)
		offset += uint32(len(pngs[i]))
	}
	for _, p := range pngs {
		out.Write(p)
	}
	return out.Bytes()
}

func main() {
	zhSVG := filepath.Join("assets", "icon", "lite-ime-zh.svg")
	smallSVG := filepath.Join("assets", "icon", "lite-ime-small.svg")
	enSVG := filepath.Join("assets", "icon", "lite-ime-en.svg")
	modeZhSVG := filepath.Join("assets", "icon", "mode-zh.svg")
	modeEnSVG := filepath.Join("assets", "icon", "mode-en.svg")

	// Skip regeneration if rsvg-convert is unavailable and pre-rendered assets already exist.
	if _, err := exec.LookPath("rsvg-convert"); err != nil {
		if _, statErr := os.Stat(filepath.Join("assets", "LiteIME.ico")); statErr == nil {
			fmt.Println("rsvg-convert not found; keeping existing pre-rendered icons")
			return
		}
		fmt.Fprintf(os.Stderr, "rsvg-convert required to generate icons: %v\n", err)
		os.Exit(1)
	}

	writeMultiICO := func(largePath, smallPath, outPath string, sizes []int) {
		pngs := make([][]byte, len(sizes))
		for i, sz := range sizes {
			src := largePath
			if smallPath != "" && sz <= 32 {
				src = smallPath
			}
			b, err := renderSVG(src, sz)
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			pngs[i] = b
		}
		if err := os.WriteFile(outPath, buildICO(sizes, pngs), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}

	icoPath := filepath.Join("assets", "LiteIME.ico")
	writeMultiICO(zhSVG, smallSVG, icoPath, []int{16, 20, 24, 32, 48, 64, 128, 256})
	writeMultiICO(modeZhSVG, "", filepath.Join("assets", "mode-zh.ico"), []int{16, 20, 24, 32, 48})
	writeMultiICO(modeEnSVG, "", filepath.Join("assets", "mode-en.ico"), []int{16, 20, 24, 32, 48})

	// Embedded high-DPI PNGs for desktop window & tray (zh + en)
	appPNG, err := renderSVG(zhSVG, 128)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	trayZhPNG, err := renderSVG(smallSVG, 64)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	trayEnPNG, err := renderSVG(enSVG, 64)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}

	writes := map[string][]byte{
		filepath.Join("internal", "desktop", "icon_app.png"):     appPNG,
		filepath.Join("internal", "desktop", "icon_tray_zh.png"): trayZhPNG,
		filepath.Join("internal", "desktop", "icon_tray_en.png"): trayEnPNG,
	}
	for p, data := range writes {
		if err := os.WriteFile(p, data, 0o644); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	fmt.Println("Generated", icoPath, "and embedded desktop PNG icons")
}
