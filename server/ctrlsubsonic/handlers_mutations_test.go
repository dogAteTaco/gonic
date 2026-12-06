package ctrlsubsonic

import (
	"net/url"
	"testing"
	"testing/synctest"

	"go.senan.xyz/gonic/db"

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
