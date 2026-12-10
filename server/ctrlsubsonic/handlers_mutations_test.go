package ctrlsubsonic

import (
	"encoding/json"
	"encoding/xml"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/synctest"

	"go.senan.xyz/gonic/db"
	"go.senan.xyz/gonic/server/ctrlsubsonic/spec"

	"github.com/stretchr/testify/require"
)

func TestStarUnstar(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	// time.Now() is stampted, testing/synctest bubble needed
	synctest.Test(t, func(*testing.T) {
		f.query(t, f.contr.ServeStar, f.admin, url.Values{
			"albumId":  {f.albumBA.SID().String()},
			"artistId": {f.artistB.SID().String()},
		})
		f.query(t, f.contr.ServeUnstar, f.admin, url.Values{
			"albumId": {f.albumAA.SID().String()},
		})
	})

	f.run(t, f.contr.ServeGetStarredTwo, f.admin,
		query{url.Values{}, "after_star_unstar", false},
	)
}

func TestBlacklistAffectsRandomSongsPerUser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	blacklistParams := url.Values{
		"id":       {f.trackAB1.SID().String()},
		"albumId":  {f.albumAB.SID().String()},
		"artistId": {f.artistB.SID().String()},
	}
	f.query(t, f.contr.ServeBlacklist, f.admin, blacklistParams)

	_, req := makeHTTPMock(url.Values{"id": {f.trackAB1.SID().String()}}, f.admin)
	trackResponse := f.contr.ServeGetSong(req)
	require.True(t, trackResponse.Track.Blacklisted)

	_, req = makeHTTPMock(url.Values{"id": {f.artistB.SID().String()}}, f.admin)
	artistResponse := f.contr.ServeGetArtist(req)
	require.True(t, artistResponse.Artist.Blacklisted)

	_, req = makeHTTPMock(url.Values{"id": {f.albumAB.SID().String()}}, f.admin)
	albumResponse := f.contr.ServeGetAlbum(req)
	require.True(t, albumResponse.Album.Blacklisted)

	_, req = makeHTTPMock(url.Values{"id": {f.trackAB1.SID().String()}}, f.alt)
	trackResponse = f.contr.ServeGetSong(req)
	require.False(t, trackResponse.Track.Blacklisted)

	_, req = makeHTTPMock(url.Values{"id": {f.artistB.SID().String()}}, f.alt)
	artistResponse = f.contr.ServeGetArtist(req)
	require.False(t, artistResponse.Artist.Blacklisted)

	_, req = makeHTTPMock(url.Values{"id": {f.albumAB.SID().String()}}, f.alt)
	albumResponse = f.contr.ServeGetAlbum(req)
	require.False(t, albumResponse.Album.Blacklisted)

	var artistBTrackIDs []int
	require.NoError(t, f.dbc.Model(db.TrackCredit{}).
		Where("artist_id=? AND role=?", f.artistB.ID, db.RoleArtist).
		Pluck("track_id", &artistBTrackIDs).Error)
	require.NotEmpty(t, artistBTrackIDs)

	var albumABTrackIDs []int
	require.NoError(t, f.dbc.Model(db.Track{}).
		Where("album_id=?", f.albumAB.ID).
		Pluck("id", &albumABTrackIDs).Error)
	require.NotEmpty(t, albumABTrackIDs)

	randomTrackIDs := func(user *db.User) map[int]bool {
		_, req := makeHTTPMock(url.Values{"size": {"100"}}, user)
		response := f.contr.ServeGetRandomSongs(req)
		require.NotNil(t, response.RandomTracks)
		ids := make(map[int]bool, len(response.RandomTracks.List))
		for _, track := range response.RandomTracks.List {
			ids[track.ID.Value] = true
		}
		return ids
	}

	adminTrackIDs := randomTrackIDs(f.admin)
	require.NotContains(t, adminTrackIDs, f.trackAB1.ID)
	for _, id := range albumABTrackIDs {
		require.NotContains(t, adminTrackIDs, id)
	}
	for _, id := range artistBTrackIDs {
		require.NotContains(t, adminTrackIDs, id)
	}

	altTrackIDs := randomTrackIDs(f.alt)
	require.Contains(t, altTrackIDs, f.trackAB1.ID)
	for _, id := range artistBTrackIDs {
		require.Contains(t, altTrackIDs, id)
	}

	f.query(t, f.contr.ServeUnblacklist, f.admin, blacklistParams)
	_, req = makeHTTPMock(url.Values{"id": {f.trackAB1.SID().String()}}, f.admin)
	trackResponse = f.contr.ServeGetSong(req)
	require.False(t, trackResponse.Track.Blacklisted)

	_, req = makeHTTPMock(url.Values{"id": {f.artistB.SID().String()}}, f.admin)
	artistResponse = f.contr.ServeGetArtist(req)
	require.False(t, artistResponse.Artist.Blacklisted)

	_, req = makeHTTPMock(url.Values{"id": {f.albumAB.SID().String()}}, f.admin)
	albumResponse = f.contr.ServeGetAlbum(req)
	require.False(t, albumResponse.Album.Blacklisted)

	adminTrackIDs = randomTrackIDs(f.admin)
	require.Contains(t, adminTrackIDs, f.trackAB1.ID)
	for _, id := range albumABTrackIDs {
		require.Contains(t, adminTrackIDs, id)
	}
	for _, id := range artistBTrackIDs {
		require.Contains(t, adminTrackIDs, id)
	}
}

func TestGetBlacklisted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	adminEntries := url.Values{
		"id":       {f.trackAB1.SID().String(), f.trackVA0.SID().String()},
		"albumId":  {f.albumAB.SID().String(), f.albumCross.SID().String()},
		"artistId": {f.artistB.SID().String(), f.artistX.SID().String()},
	}
	f.query(t, f.contr.ServeBlacklist, f.admin, adminEntries)
	f.query(t, f.contr.ServeBlacklist, f.alt, url.Values{
		"artistId": {f.artistA.SID().String()},
	})

	get := func(user *db.User, folder string) *spec.StarredTwo {
		t.Helper()
		values := url.Values{}
		if folder != "" {
			values.Set("musicFolderId", folder)
		}
		_, req := makeHTTPMock(values, user)
		response := f.contr.ServeGetBlacklisted(req)
		require.Nil(t, response.Error)
		require.NotNil(t, response.Blacklisted)
		return response.Blacklisted
	}

	all := get(f.admin, "")
	require.Len(t, all.Artists, 2)
	require.Len(t, all.Albums, 2)
	require.Len(t, all.Tracks, 2)
	artistIDs := make([]int, 0, len(all.Artists))
	for _, artist := range all.Artists {
		require.True(t, artist.Blacklisted)
		artistIDs = append(artistIDs, artist.ID.Value)
	}
	require.ElementsMatch(t, []int{f.artistB.ID, f.artistX.ID}, artistIDs)
	for _, album := range all.Albums {
		require.True(t, album.Blacklisted)
	}
	for _, track := range all.Tracks {
		require.True(t, track.Blacklisted)
	}

	folder0 := get(f.admin, "0")
	require.Len(t, folder0.Artists, 1)
	require.Equal(t, f.artistB.ID, folder0.Artists[0].ID.Value)
	require.Len(t, folder0.Albums, 1)
	require.Equal(t, f.albumAB.ID, folder0.Albums[0].ID.Value)
	require.Len(t, folder0.Tracks, 1)
	require.Equal(t, f.trackAB1.ID, folder0.Tracks[0].ID.Value)

	folder1 := get(f.admin, "1")
	require.Len(t, folder1.Artists, 1)
	require.Equal(t, f.artistX.ID, folder1.Artists[0].ID.Value)
	require.Len(t, folder1.Albums, 1)
	require.Equal(t, f.albumCross.ID, folder1.Albums[0].ID.Value)
	require.Len(t, folder1.Tracks, 1)
	require.Equal(t, f.trackVA0.ID, folder1.Tracks[0].ID.Value)

	alt := get(f.alt, "1")
	require.Len(t, alt.Artists, 1)
	require.Equal(t, f.artistA.ID, alt.Artists[0].ID.Value)
	require.Empty(t, alt.Albums)
	require.Empty(t, alt.Tracks)

	f.query(t, f.contr.ServeUnblacklist, f.admin, adminEntries)
	empty := get(f.admin, "")
	require.Empty(t, empty.Artists)
	require.Empty(t, empty.Albums)
	require.Empty(t, empty.Tracks)
}

func TestGetBlacklistedRoute(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.query(t, f.contr.ServeBlacklist, f.admin, url.Values{
		"id":       {f.trackAB1.SID().String()},
		"albumId":  {f.albumAB.SID().String()},
		"artistId": {f.artistB.SID().String()},
	})
	controller, err := New(f.dbc, nil, false, f.contr.musicPaths, "", "", nil, nil, nil, nil, nil, f.contr.transcoder, nil, nil, nil, nil, f.contr.resolveProxyPath)
	require.NoError(t, err)

	for _, format := range []string{"json", "xml"} {
		t.Run(format, func(t *testing.T) {
			values := url.Values{"u": {f.admin.Name}, "p": {f.admin.Password}, "v": {"1"}, "c": {mockClientName}, "f": {format}}
			req := httptest.NewRequest("GET", "/getBlacklisted?"+values.Encode(), nil)
			recorder := httptest.NewRecorder()
			controller.ServeHTTP(recorder, req)
			require.Equal(t, 200, recorder.Code)
			if format == "json" {
				var payload struct {
					Response spec.Response `json:"subsonic-response"`
				}
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
				require.NotNil(t, payload.Response.Blacklisted)
				require.Len(t, payload.Response.Blacklisted.Artists, 1)
				require.Len(t, payload.Response.Blacklisted.Albums, 1)
				require.Len(t, payload.Response.Blacklisted.Tracks, 1)
			} else {
				var response struct {
					Blacklisted *struct {
						Artists []struct{} `xml:"artist"`
						Albums  []struct{} `xml:"album"`
						Tracks  []struct {
							ID          string `xml:"id,attr"`
							Blacklisted bool   `xml:"blacklisted,attr"`
						} `xml:"song"`
					} `xml:"blacklisted"`
				}
				require.NoError(t, xml.Unmarshal(recorder.Body.Bytes(), &response))
				require.NotNil(t, response.Blacklisted)
				require.Len(t, response.Blacklisted.Artists, 1)
				require.Len(t, response.Blacklisted.Albums, 1)
				require.Len(t, response.Blacklisted.Tracks, 1)
				require.Equal(t, f.trackAB1.SID().String(), response.Blacklisted.Tracks[0].ID)
				require.True(t, response.Blacklisted.Tracks[0].Blacklisted)
			}
		})
	}
}

func TestBacklog(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	entries := url.Values{
		"id":       {f.trackAB1.SID().String()},
		"albumId":  {f.albumAB.SID().String()},
		"artistId": {f.artistB.SID().String()},
	}
	get := func(user *db.User) *spec.StarredTwo {
		t.Helper()
		_, req := makeHTTPMock(url.Values{}, user)
		response := f.contr.ServeGetBacklog(req)
		require.Nil(t, response.Error)
		require.NotNil(t, response.Backlog)
		return response.Backlog
	}

	f.query(t, f.contr.ServeBacklog, f.admin, entries)
	f.query(t, f.contr.ServeBacklog, f.admin, entries) // idempotent

	got := get(f.admin)
	require.Len(t, got.Artists, 1)
	require.Len(t, got.Albums, 1)
	require.Len(t, got.Tracks, 1)
	require.True(t, got.Artists[0].Backlogged)
	require.True(t, got.Albums[0].Backlogged)
	require.True(t, got.Tracks[0].Backlogged)
	require.False(t, got.Tracks[0].Blacklisted)

	other := get(f.alt)
	require.Empty(t, other.Artists)
	require.Empty(t, other.Albums)
	require.Empty(t, other.Tracks)

	f.query(t, f.contr.ServeUnbacklog, f.admin, entries)
	empty := get(f.admin)
	require.Empty(t, empty.Artists)
	require.Empty(t, empty.Albums)
	require.Empty(t, empty.Tracks)
}

func TestSetRating(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	f.query(t, f.contr.ServeSetRating, f.admin, url.Values{
		"id":     {f.albumVA.SID().String()},
		"rating": {"2"},
	})
	f.query(t, f.contr.ServeSetRating, f.admin, url.Values{
		"id":     {f.albumVA.SID().String()},
		"rating": {"5"},
	})
	f.query(t, f.contr.ServeSetRating, f.admin, url.Values{
		"id":     {f.albumAA.SID().String()},
		"rating": {"0"},
	})
	f.query(t, f.contr.ServeSetRating, f.admin, url.Values{
		"id":     {f.trackVA0.SID().String()},
		"rating": {"4"},
	})
	f.query(t, f.contr.ServeSetRating, f.admin, url.Values{
		"id":     {f.artistB.SID().String()},
		"rating": {"3"},
	})

	f.run(t, f.contr.ServeGetAlbum, f.admin,
		query{url.Values{"id": {f.albumVA.SID().String()}}, "set_rating_album_va", false},
		query{url.Values{"id": {f.albumAA.SID().String()}}, "set_rating_album_aa_cleared", false},
	)
	f.run(t, f.contr.ServeGetArtist, f.admin,
		query{url.Values{"id": {f.artistB.SID().String()}}, "set_rating_artist_b", false},
	)
}
