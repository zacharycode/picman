package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// TrashItem matches Picman v1's .picman/trash/trash.json record schema.
type TrashItem struct {
	ID                   string        `json:"id"`
	Name                 string        `json:"name"`
	Kind                 AssetKind     `json:"kind"`
	OriginalRelativePath string        `json:"originalRelativePath"`
	TrashFileName        string        `json:"trashFileName"`
	TrashFilePath        string        `json:"trashFilePath"`
	SizeKB               uint64        `json:"sizeKb"`
	DeletedAt            string        `json:"deletedAt"`
	Metadata             AssetMetadata `json:"metadata"`
	// ReplacedBy is set when the file was replaced by a compressed copy: the
	// copy's library-relative path. Undoing the compression swaps them back.
	ReplacedBy string `json:"replacedBy,omitempty"`
	// Width and Height of the original, kept with ReplacedBy so an undo
	// restores the asset without probing it again.
	Width  uint32 `json:"width,omitempty"`
	Height uint32 `json:"height,omitempty"`
}

func TrashDir(root string) string {
	return filepath.Join(root, MetadataDirName, TrashDirName)
}

func TrashIndexPath(root string) string {
	return filepath.Join(TrashDir(root), TrashIndexFileName)
}

func ReadTrash(root string) ([]TrashItem, error) {
	path := TrashIndexPath(root)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return []TrashItem{}, nil
	}
	if err != nil {
		return nil, err
	}
	var items []TrashItem
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("[")) {
		if err := json.Unmarshal(data, &items); err != nil {
			return nil, err
		}
	} else {
		var manifest struct {
			Items []TrashItem `json:"items"`
		}
		if err := json.Unmarshal(data, &manifest); err != nil {
			return nil, err
		}
		items = manifest.Items
	}
	trashDir := TrashDir(root)
	for i := range items {
		name := items[i].TrashFileName
		if name == "" || strings.HasPrefix(name, ".") || filepath.Base(name) != name || name == TrashIndexFileName {
			return nil, fmt.Errorf("回收站清单中的文件名无效")
		}
		items[i].TrashFilePath = filepath.Join(trashDir, items[i].TrashFileName)
	}
	return items, nil
}

func WriteTrash(root string, items []TrashItem) error {
	if items == nil {
		items = []TrashItem{}
	}
	data, err := json.MarshalIndent(map[string]any{"items": items}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(TrashIndexPath(root), data, 0o644)
}
