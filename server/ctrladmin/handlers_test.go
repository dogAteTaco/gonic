package ctrladmin

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/deps"
	"go.senan.xyz/gonic/infocache/albuminfocache"
	"go.senan.xyz/gonic/infocache/artistinfocache"
	"go.senan.xyz/gonic/lastfm"
	"go.senan.xyz/gonic/lastfm/mockclient"
	"go.senan.xyz/gonic/mockfs"
	"go.senan.xyz/gonic/scanner"
	"go.senan.xyz/gonic/server/ctrladmin/adminui"
)

func TestHomeShowsUnavailableMusic(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)
	m.AddItems()
	m.ScanAndClean()
	require.NoError(t, m.DB().Model(&db.Track{}).Where("filename=?", "track-0.flac").
		UpdateColumn("currently_unavailable", true).Error)
	var user db.User
	require.NoError(t, m.DB().First(&user).Error)
	c := &Controller{dbc: m.DB(), scanner: scanner.New(nil, m.DB(), nil, m.TagReader(), "", false, nil)}
	req := httptest.NewRequest(http.MethodGet, "/admin/home", nil)
	req = req.WithContext(context.WithValue(req.Context(), CtxUser, &user))
	page := httptest.NewRecorder()
	respHandler(adminui.TemplatesFS, func(path string) string { return path })(c.ServeHome).ServeHTTP(page, req)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), "unavailable music")
	require.Contains(t, page.Body.String(), "9 unavailable tracks")
	require.Contains(t, page.Body.String(), m.TmpDir())
}

func TestDeleteUnavailableConfirmation(t *testing.T) {
	t.Parallel()
	m := mockfs.New(t)
	m.AddItems()
	m.ScanAndClean()
	dbc := m.DB()
	var tracks []db.Track
	require.NoError(t, dbc.Preload("Album").Limit(2).Find(&tracks).Error)
	require.Len(t, tracks, 2)
	var user db.User
	require.NoError(t, dbc.First(&user).Error)
	missing, available := tracks[0], tracks[1]
	require.NoError(t, dbc.Model(&db.Track{}).Where("id=?", missing.ID).UpdateColumn("currently_unavailable", true).Error)
	require.NoError(t, dbc.Create(&db.Bookmark{UserID: user.ID, EntryIDType: db.BookmarkEntryTrack, EntryID: missing.ID}).Error)
	require.NoError(t, dbc.Create(&db.TrackStar{UserID: user.ID, TrackID: missing.ID}).Error)
	c := &Controller{dbc: dbc, scanner: scanner.New(nil, dbc, nil, m.TagReader(), "", false, nil)}
	req := httptest.NewRequest(http.MethodGet, "/admin/delete_unavailable", nil)
	req = req.WithContext(context.WithValue(req.Context(), CtxUser, &user))
	confirmation := c.ServeDeleteUnavailable(req)
	require.Equal(t, 1, confirmation.data.UnavailableCount)
	page := httptest.NewRecorder()
	respHandler(adminui.TemplatesFS, func(path string) string { return path })(c.ServeDeleteUnavailable).ServeHTTP(page, req)
	require.Equal(t, http.StatusOK, page.Code)
	require.Contains(t, page.Body.String(), missing.Album.RootDir)
	require.Contains(t, page.Body.String(), "1 unavailable tracks")
	require.Contains(t, page.Body.String(), "play history")

	post := func(fingerprint string) *Response {
		form := url.Values{"fingerprint": {fingerprint}}
		r := httptest.NewRequest(http.MethodPost, "/admin/delete_unavailable_do", strings.NewReader(form.Encode()))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		return c.ServeDeleteUnavailableDo(r)
	}
	require.NoError(t, dbc.Model(&db.Track{}).Where("id=?", available.ID).UpdateColumn("currently_unavailable", true).Error)
	require.Contains(t, post(confirmation.data.UnavailableFingerprint).flashW[0], "changed")
	require.NoError(t, dbc.Model(&db.Track{}).Where("id=?", available.ID).UpdateColumn("currently_unavailable", false).Error)
	require.True(t, c.scanner.StartScanning())
	require.Contains(t, post(confirmation.data.UnavailableFingerprint).flashW[0], "scan")
	c.scanner.StopScanning()
	require.Empty(t, post(confirmation.data.UnavailableFingerprint).flashW)

	var count int
	require.NoError(t, dbc.Model(&db.Track{}).Where("id=?", missing.ID).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, dbc.Model(&db.Track{}).Where("id=?", available.ID).Count(&count).Error)
	require.Equal(t, 1, count)
	require.NoError(t, dbc.Model(&db.Bookmark{}).Where("entry_id_type=? AND entry_id=?", db.BookmarkEntryTrack, missing.ID).Count(&count).Error)
	require.Zero(t, count)
	require.NoError(t, dbc.Model(&db.TrackStar{}).Where("track_id=?", missing.ID).Count(&count).Error)
	require.Zero(t, count)
	require.FileExists(t, missing.AbsPath())
}

func TestUpdateLastFMLanguage(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name, previous, submitted, language string
		refresh                             bool
	}{
		{name: "set language", submitted: "de", language: "de", refresh: true},
		{name: "change language", previous: "de", submitted: "fr", language: "fr", refresh: true},
		{name: "restore default", previous: "de", refresh: true},
		{name: "keep language", previous: "de", submitted: " DE ", language: "de"},
		{name: "keep default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			dbc, err := db.NewMock(deps.DBDriverOptions())
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, dbc.Close()) })
			require.NoError(t, dbc.Migrate(db.MigrationContext{}))
			require.NoError(t, dbc.SetSetting(db.LastFMLanguage, tc.previous))

			artist := db.Artist{Name: "artist"}
			album := db.Album{RightPath: "album", TagAlbumArtist: "artist", TagTitle: "album"}
			require.NoError(t, dbc.Create(&artist).Error)
			require.NoError(t, dbc.Create(&album).Error)
			require.NoError(t, dbc.Create(&db.ArtistInfo{ID: artist.ID, LastFMBiography: "cached biography"}).Error)
			require.NoError(t, dbc.Create(&db.AlbumInfo{ID: album.ID, LastFMNotes: "cached notes"}).Error)

			controller := &Controller{dbc: dbc}
			form := url.Values{"api_key": {"key"}, "secret": {"secret"}, "lang": {tc.submitted}}
			req := httptest.NewRequest(http.MethodPost, "/admin/update_lastfm_api_key_do", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			resp := controller.ServeUpdateLastFMAPIKeyDo(req)
			require.Empty(t, resp.flashW)
			require.Equal(t, "/admin/home", resp.redirect)

			get := httptest.NewRequest(http.MethodGet, "/admin/update_lastfm_api_key", nil)
			get = get.WithContext(context.WithValue(get.Context(), CtxUser, &db.User{Name: "admin"}))
			page := httptest.NewRecorder()
			render := respHandler(adminui.TemplatesFS, func(path string) string { return path })
			render(controller.ServeUpdateLastFMAPIKey).ServeHTTP(page, get)
			require.Equal(t, http.StatusOK, page.Code)
			require.Contains(t, page.Body.String(), fmt.Sprintf(`id="lang" name="lang" value="%s"`, tc.language))

			var lookups atomic.Int32
			client := lastfm.NewClientCustom("agent", mockclient.New(t, func(w http.ResponseWriter, r *http.Request) {
				params := r.URL.Query()
				switch params.Get("method") {
				case "artist.getInfo":
					lookups.Add(1)
					require.Equal(t, tc.language, params.Get("lang"))
					require.Equal(t, tc.language != "", params.Has("lang"))
					fmt.Fprint(w, `<lfm><artist><bio><summary>new biography</summary></bio></artist></lfm>`)
				case "album.getInfo":
					lookups.Add(1)
					require.Equal(t, tc.language, params.Get("lang"))
					require.Equal(t, tc.language != "", params.Has("lang"))
					fmt.Fprint(w, `<lfm><album><wiki><content>new notes</content></wiki></album></lfm>`)
				default:
					fmt.Fprint(w, `<lfm></lfm>`)
				}
			}), func() (string, string, string, error) {
				language, err := dbc.GetSetting(db.LastFMLanguage)
				return "key", "secret", language, err
			})
			artistCache := artistinfocache.New(dbc, client, nil)
			albumCache := albuminfocache.New(dbc, client, nil)
			artistInfo, err := artistCache.GetOrLookup(context.Background(), artist.ID)
			require.NoError(t, err)
			albumInfo, err := albumCache.GetOrLookup(context.Background(), album.ID)
			require.NoError(t, err)
			if !tc.refresh {
				require.Equal(t, int32(0), lookups.Load())
				require.Equal(t, "cached biography", artistInfo.LastFMBiography)
				require.Equal(t, "cached notes", albumInfo.LastFMNotes)
				return
			}
			updatedArtist, err := artistCache.GetOrLookup(context.Background(), artist.ID)
			require.NoError(t, err)
			updatedAlbum, err := albumCache.GetOrLookup(context.Background(), album.ID)
			require.NoError(t, err)
			require.Equal(t, int32(2), lookups.Load())
			require.Equal(t, "new biography", updatedArtist.LastFMBiography)
			require.Equal(t, "new notes", updatedAlbum.LastFMNotes)
		})
	}
}
