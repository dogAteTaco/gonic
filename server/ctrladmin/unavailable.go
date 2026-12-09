package ctrladmin

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"

	"go.senan.xyz/gonic/db"
)

type unavailableTrack struct {
	ID      int
	RootDir string
}

func unavailableSnapshot(dbc *db.DB) ([]unavailableMusic, int, string, error) {
	var tracks []unavailableTrack
	err := dbc.Model(&db.Track{}).
		Select("tracks.id, albums.root_dir").
		Joins("JOIN albums ON albums.id=tracks.album_id").
		Where("tracks.currently_unavailable=?", true).
		Order("albums.root_dir, tracks.id").
		Scan(&tracks).Error
	if err != nil {
		return nil, 0, "", err
	}
	groups := make([]unavailableMusic, 0)
	hash := sha256.New()
	for _, track := range tracks {
		if len(groups) == 0 || groups[len(groups)-1].RootDir != track.RootDir {
			groups = append(groups, unavailableMusic{RootDir: track.RootDir})
		}
		groups[len(groups)-1].Count++
		fmt.Fprintf(hash, "%d:%d:%s;", track.ID, len(track.RootDir), track.RootDir)
	}
	return groups, len(tracks), fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func (c *Controller) ServeDeleteUnavailable(_ *http.Request) *Response {
	data := &templateData{IsScanning: c.scanner.IsScanning()}
	var err error
	data.UnavailableMusic, data.UnavailableCount, data.UnavailableFingerprint, err = unavailableSnapshot(c.dbc)
	if err != nil {
		return &Response{code: 500, err: fmt.Sprintf("error finding unavailable tracks: %v", err)}
	}
	return &Response{template: "delete_unavailable.tmpl", data: data}
}

func (c *Controller) ServeDeleteUnavailableDo(r *http.Request) *Response {
	if !c.scanner.StartScanning() {
		return &Response{redirect: "/admin/home", flashW: []string{"cannot delete unavailable tracks while a scan is running"}}
	}
	defer c.scanner.StopScanning()

	var count int
	errChanged := errors.New("unavailable tracks changed; review the confirmation again")
	err := c.dbc.Transaction(func(tx *db.DB) error {
		_, n, fingerprint, err := unavailableSnapshot(tx)
		if err != nil {
			return err
		}
		if n == 0 || r.FormValue("fingerprint") != fingerprint {
			return errChanged
		}
		ids := tx.Model(&db.Track{}).Select("id").Where("currently_unavailable=?", true).SubQuery()
		if err := tx.Where("entry_id_type=? AND entry_id IN ?", db.BookmarkEntryTrack, ids).Delete(&db.Bookmark{}).Error; err != nil {
			return err
		}
		result := tx.Where("currently_unavailable=?", true).Delete(&db.Track{})
		count = int(result.RowsAffected)
		return result.Error
	})
	if err != nil {
		return &Response{redirect: "/admin/home", flashW: []string{fmt.Sprintf("could not delete unavailable tracks: %v", err)}}
	}
	return &Response{redirect: "/admin/home", flashN: []string{fmt.Sprintf("deleted %d unavailable tracks", count)}}
}
