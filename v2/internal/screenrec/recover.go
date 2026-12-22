package screenrec

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Markers in the names of recording files. The recorder writes
// "<name>（录制中）.mp4" (and "-2", "-3" … for parts after an encoder failure)
// and renames it when saved, so a file with InProgressMarker that is not
// being recorded was left by a crash.
const (
	InProgressMarker = "（录制中）"
	RecoveredMarker  = "（已恢复）"
	BrokenMarker     = "（未完成）"
)

// FindUnfinished lists the recordings in dir that a crash left unfinished.
func FindUnfinished(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if e.Type().IsRegular() && strings.Contains(name, InProgressMarker) && strings.EqualFold(filepath.Ext(name), ".mp4") {
			out = append(out, filepath.Join(dir, name))
		}
	}
	return out, nil
}

// TrimIncomplete cuts a recording that ended mid-write back to its last whole
// fragment. It removes a top-level box that runs past the end of the file,
// the box being written when the writer stopped (AVAssetWriter leaves its
// size 0 until the box is done), and the half of a fragment left without
// the other: fragments are a movie fragment header ("moof") and its data
// ("mdat"), and AVAssetWriter writes the data first. It returns the size kept,
// and an error when the file has no movie header ("moov"), so nothing in it
// can play.
func TrimIncomplete(path string) (int64, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 0, err
	}
	size := info.Size()
	type box struct {
		typ      string
		off, end int64
	}
	var (
		boxes  []box
		off    int64
		header [16]byte
	)
	for size-off >= 8 {
		if _, err := f.ReadAt(header[:8], off); err != nil && !errors.Is(err, io.EOF) {
			return 0, err
		}
		boxSize := int64(binary.BigEndian.Uint32(header[:4]))
		typ := string(header[4:8])
		headerLen := int64(8)
		if boxSize == 1 {
			if size-off < 16 {
				break
			}
			if _, err := f.ReadAt(header[8:16], off+8); err != nil && !errors.Is(err, io.EOF) {
				return 0, err
			}
			boxSize = int64(binary.BigEndian.Uint64(header[8:16]))
			headerLen = 16
		}
		// Size 0 ("to the end of the file") is the box the writer was still
		// writing; a box past the end was cut off.
		if boxSize < headerLen || off+boxSize > size || !printableType(typ) {
			break
		}
		boxes = append(boxes, box{typ, off, off + boxSize})
		off += boxSize
	}
	sawMovie := false
	firstFragment := -1
	for i, b := range boxes {
		if b.typ == "moov" {
			sawMovie = true
		}
		if b.typ == "moof" && firstFragment < 0 {
			firstFragment = i
		}
	}
	// Drop a trailing half fragment: data whose header never came, when the
	// data goes first, or a header whose data never came, when it goes last.
	if n := len(boxes); n > 0 && firstFragment >= 0 {
		dataFirst := firstFragment > 0 && boxes[firstFragment-1].typ == "mdat"
		last := boxes[n-1].typ
		if dataFirst && last == "mdat" || !dataFirst && last == "moof" {
			boxes = boxes[:n-1]
		}
	}
	var keep int64
	if len(boxes) > 0 {
		keep = boxes[len(boxes)-1].end
	}
	if !sawMovie {
		return keep, fmt.Errorf("%s: %w", filepath.Base(path), ErrUnreadable)
	}
	if keep < size {
		if err := f.Truncate(keep); err != nil {
			return 0, err
		}
		if err := f.Sync(); err != nil {
			return 0, err
		}
	}
	return keep, nil
}

func printableType(t string) bool {
	for i := 0; i < len(t); i++ {
		if t[i] < 0x20 || t[i] > 0x7e {
			return false
		}
	}
	return true
}

// Recover turns an unfinished recording into a regular movie next to it,
// named "<name>（已恢复）.mp4", and removes the unfinished file. When the file
// cannot be recovered it is renamed "<name>（未完成）.mp4" and kept, so that it
// is not tried again and nothing is thrown away.
func Recover(ctx context.Context, r Recorder, path string) (string, Probe, error) {
	dir, name := filepath.Split(path)
	base := strings.TrimSuffix(name, filepath.Ext(name))
	part := ""
	if i := strings.Index(base, InProgressMarker); i >= 0 {
		part = base[i+len(InProgressMarker):] // "-2" for later parts
		base = base[:i]
	}
	keepBroken := func(cause error) (string, Probe, error) {
		broken := uniquePath(dir, base+BrokenMarker+part, ".mp4")
		if err := os.Rename(path, broken); err != nil {
			return "", Probe{}, errors.Join(cause, err)
		}
		return broken, Probe{}, cause
	}
	if _, err := TrimIncomplete(path); err != nil {
		return keepBroken(err)
	}
	dst := uniquePath(dir, base+RecoveredMarker+part, ".mp4")
	probe, err := r.Repair(ctx, path, dst)
	if err != nil || probe.Duration <= 0 || probe.VideoTracks == 0 {
		_ = os.Remove(dst)
		if err == nil {
			err = ErrUnreadable
		}
		return keepBroken(err)
	}
	if err := os.Remove(path); err != nil {
		return dst, probe, err
	}
	return dst, probe, nil
}

// uniquePath is dir/name+ext, or dir/name 2+ext … when that exists.
func uniquePath(dir, name, ext string) string {
	p := filepath.Join(dir, name+ext)
	for n := 2; ; n++ {
		if _, err := os.Lstat(p); errors.Is(err, os.ErrNotExist) {
			return p
		}
		p = filepath.Join(dir, fmt.Sprintf("%s %d%s", name, n, ext))
	}
}
