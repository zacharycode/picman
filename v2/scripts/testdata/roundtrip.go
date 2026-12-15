package main

import (
	"os"
	"picman/internal/imaging"
	"picman/internal/library"
	"picman/internal/protocol"
)

func check(e error) {
	if e != nil {
		panic(e)
	}
}
func main() {
	root := os.Getenv("PICMAN_ROUNDTRIP")
	if root == "" {
		panic("no test library")
	}
	c, ok := library.LoadFromSnapshot(root)
	if !ok || len(c.Assets) != 2 || !c.Assets[c.FindIndexByID("Icons/keep.png")].ThumbnailReady {
		panic("invalid v1 catalog")
	}
	c, err := library.ScanDirectory(root)
	check(err)
	if !c.Assets[c.FindIndexByID("Icons/keep.png")].ThumbnailReady {
		panic("v1 thumbnail not found")
	}
	trash, err := protocol.ReadTrash(root)
	check(err)
	_, err = c.RestoreFromTrash([]string{trash[0].ID})
	check(err)
	check(c.SetNote(c.FindIndexByID("Icons/restore.png"), "Go 修改"))
	_, err = c.MoveToTrash([]int{c.FindIndexByID("Icons/trash.png")})
	check(err)
	for i := range c.Assets {
		r := &c.Assets[i]
		if r.ThumbnailReady {
			continue
		}
		p, w, h, tw, th, _, thash, _, e := imaging.GenerateOne(root, r, true)
		check(e)
		r.ThumbnailReady = true
		r.ThumbnailPath = p
		r.ThumbHash = thash
		r.Width = w
		r.Height = h
		r.ThumbWidth = tw
		r.ThumbHeight = th
	}
	check(c.SaveSnapshot())
}
