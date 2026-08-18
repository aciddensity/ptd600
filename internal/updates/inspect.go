package updates

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"brother-d600-updater/internal/pd3"
)

const (
	maxPackageLength  = 64 << 20
	maxNestedFileSize = 64 << 20
)

type Package struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	PDZ    []PDZ  `json:"pdz"`
}

type PDZ struct {
	Name   string  `json:"name"`
	SHA256 string  `json:"sha256"`
	Images []Image `json:"images"`
}

type Image struct {
	Name          string `json:"name"`
	Size          int    `json:"size"`
	SHA256        string `json:"sha256"`
	PayloadSHA256 string `json:"payload_sha256"`
	pd3.Header
	Descriptor []byte `json:"-"`
	Payload    []byte `json:"-"`
}

func Inspect(path string) (Package, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Package{}, fmt.Errorf("read update package: %w", err)
	}
	if len(data) > maxPackageLength {
		return Package{}, fmt.Errorf("update package is %d bytes; limit is %d", len(data), maxPackageLength)
	}

	outer, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return Package{}, fmt.Errorf("open update ZIP: %w", err)
	}
	packageHash := sha256.Sum256(data)
	result := Package{Path: path, SHA256: hex.EncodeToString(packageHash[:])}

	for _, entry := range outer.File {
		if !strings.EqualFold(filepath.Ext(entry.Name), ".pdz") {
			continue
		}
		if entry.UncompressedSize64 > maxNestedFileSize {
			return Package{}, fmt.Errorf("PDZ %q is %d bytes; limit is %d", entry.Name, entry.UncompressedSize64, maxNestedFileSize)
		}
		reader, err := entry.Open()
		if err != nil {
			return Package{}, fmt.Errorf("open PDZ %q: %w", entry.Name, err)
		}
		pdzData, err := io.ReadAll(io.LimitReader(reader, maxNestedFileSize+1))
		closeErr := reader.Close()
		if err != nil {
			return Package{}, fmt.Errorf("read PDZ %q: %w", entry.Name, err)
		}
		if closeErr != nil {
			return Package{}, fmt.Errorf("close PDZ %q: %w", entry.Name, closeErr)
		}
		if len(pdzData) > maxNestedFileSize {
			return Package{}, fmt.Errorf("PDZ %q exceeds the %d-byte limit", entry.Name, maxNestedFileSize)
		}

		pdzArchive, err := zip.NewReader(bytes.NewReader(pdzData), int64(len(pdzData)))
		if err != nil {
			return Package{}, fmt.Errorf("open PDZ %q as ZIP: %w", entry.Name, err)
		}
		pdzHash := sha256.Sum256(pdzData)
		pdz := PDZ{Name: entry.Name, SHA256: hex.EncodeToString(pdzHash[:])}
		for _, imageEntry := range pdzArchive.File {
			if !strings.EqualFold(filepath.Ext(imageEntry.Name), ".pd3") {
				continue
			}
			if imageEntry.UncompressedSize64 > maxNestedFileSize {
				return Package{}, fmt.Errorf("PD3 %q is %d bytes; limit is %d", imageEntry.Name, imageEntry.UncompressedSize64, maxNestedFileSize)
			}
			imageReader, err := imageEntry.Open()
			if err != nil {
				return Package{}, fmt.Errorf("open PD3 %q: %w", imageEntry.Name, err)
			}
			imageData, err := io.ReadAll(io.LimitReader(imageReader, maxNestedFileSize+1))
			closeErr := imageReader.Close()
			if err != nil {
				return Package{}, fmt.Errorf("read PD3 %q: %w", imageEntry.Name, err)
			}
			if closeErr != nil {
				return Package{}, fmt.Errorf("close PD3 %q: %w", imageEntry.Name, closeErr)
			}
			image, err := parsePD3(imageEntry.Name, imageData)
			if err != nil {
				return Package{}, fmt.Errorf("parse PD3 %q: %w", imageEntry.Name, err)
			}
			pdz.Images = append(pdz.Images, image)
		}
		if len(pdz.Images) == 0 {
			return Package{}, fmt.Errorf("PDZ %q contains no PD3 images", entry.Name)
		}
		result.PDZ = append(result.PDZ, pdz)
	}

	if len(result.PDZ) == 0 {
		return Package{}, fmt.Errorf("update package contains no PDZ files")
	}
	return result, nil
}

func parsePD3(name string, data []byte) (Image, error) {
	header, err := pd3.ParseHeader(data)
	if err != nil {
		return Image{}, err
	}
	headerLength := int(header.HeaderLength)
	if uint64(header.PayloadLength) != uint64(len(data)-headerLength) {
		return Image{}, fmt.Errorf("declared payload is %d bytes; actual payload is %d", header.PayloadLength, len(data)-headerLength)
	}
	imageHash := sha256.Sum256(data)
	payloadHash := sha256.Sum256(data[headerLength:])

	return Image{
		Name:          name,
		Size:          len(data),
		SHA256:        hex.EncodeToString(imageHash[:]),
		PayloadSHA256: hex.EncodeToString(payloadHash[:]),
		Header:        header,
		Descriptor:    data[:headerLength],
		Payload:       data[headerLength:],
	}, nil
}
