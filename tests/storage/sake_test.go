package storage_test

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// sakeStores returns the memory store and, with REOPENEDSPY_TEST_DATABASE_URL, a
// migrated PostgreSQL store with the sake tables emptied.
func sakeStores(t *testing.T) map[string]storage.Sake {
	out := map[string]storage.Sake{"memory": storage.NewMemory()}
	url := os.Getenv("REOPENEDSPY_TEST_DATABASE_URL")
	if url == "" {
		return out
	}
	ctx := context.Background()
	pg, err := storage.OpenPostgres(ctx, url)
	require.NoError(t, err)
	t.Cleanup(pg.Close)
	_, err = pg.Pool().Exec(ctx, `TRUNCATE sake_ratings, sake_records, sake_tables, sake_files, sake_file_counters,
		competition_reports, competition_intentions, competition_sessions, player_progress, leaderboards,
		gsa_services, gsa_files, gsa_detection, gsa_visible_services, gsa_user_images, gsa_user_files`)
	require.NoError(t, err)
	out["postgres"] = pg
	return out
}

func TestSakeRecords(t *testing.T) {
	for name, s := range sakeStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			ok, err := s.SakeTableExists(ctx, 1000, "scores")
			require.NoError(t, err)
			require.False(t, ok)

			f := map[string]storage.SakeField{"score": {Type: "int", Value: "10"}, "name": {Type: "ascii", Value: "Synth"}}
			id1, err := s.SakeCreateRecord(ctx, 1000, "scores", 11, f)
			require.NoError(t, err)
			require.EqualValues(t, 1, id1)
			id2, err := s.SakeCreateRecord(ctx, 1000, "scores", 12, map[string]storage.SakeField{"score": {Type: "int", Value: "20"}})
			require.NoError(t, err)
			require.EqualValues(t, 2, id2)
			other, err := s.SakeCreateRecord(ctx, 1001, "scores", 11, nil)
			require.NoError(t, err)
			require.EqualValues(t, 1, other, "record IDs are per game and table")
			ok, err = s.SakeTableExists(ctx, 1000, "scores")
			require.NoError(t, err)
			require.True(t, ok)

			require.ErrorIs(t, s.SakeUpdateRecord(ctx, 1000, "scores", id1, 12, f), storage.ErrNotFound, "not the owner")
			require.NoError(t, s.SakeUpdateRecord(ctx, 1000, "scores", id1, 11, map[string]storage.SakeField{"score": {Type: "int", Value: "15"}}))

			recs, err := s.SakeRecords(ctx, storage.SakeRecordQuery{GameID: 1000, Table: "scores"})
			require.NoError(t, err)
			require.Len(t, recs, 2)
			require.Equal(t, "15", recs[0].Fields["score"].Value)
			require.Equal(t, "Synth", recs[0].Fields["name"].Value, "updates merge fields")

			recs, err = s.SakeRecords(ctx, storage.SakeRecordQuery{GameID: 1000, Table: "scores", OwnerIDs: []int64{12}})
			require.NoError(t, err)
			require.Len(t, recs, 1)
			require.Equal(t, id2, recs[0].RecordID)
			recs, err = s.SakeRecords(ctx, storage.SakeRecordQuery{GameID: 1000, Table: "scores", RecordIDs: []int64{id1, 99}})
			require.NoError(t, err)
			require.Len(t, recs, 1)

			r, err := s.SakeRateRecord(ctx, 1000, "scores", id1, 12, 4)
			require.NoError(t, err)
			require.Equal(t, 1, r.NumRatings)
			r, err = s.SakeRateRecord(ctx, 1000, "scores", id1, 13, 1)
			require.NoError(t, err)
			require.Equal(t, 2, r.NumRatings)
			require.InDelta(t, 2.5, r.AverageRating, 1e-9)
			require.Equal(t, 1, r.MyRating)
			r, err = s.SakeRateRecord(ctx, 1000, "scores", id1, 13, 5)
			require.NoError(t, err)
			require.InDelta(t, 4.5, r.AverageRating, 1e-9)
			_, err = s.SakeRateRecord(ctx, 1000, "scores", 77, 13, 5)
			require.ErrorIs(t, err, storage.ErrNotFound)
			recs, err = s.SakeRecords(ctx, storage.SakeRecordQuery{GameID: 1000, Table: "scores", RecordIDs: []int64{id1}, RaterID: 12})
			require.NoError(t, err)
			require.Equal(t, 4, recs[0].MyRating)

			require.ErrorIs(t, s.SakeDeleteRecord(ctx, 1000, "scores", id1, 12), storage.ErrNotFound)
			require.NoError(t, s.SakeDeleteRecord(ctx, 1000, "scores", id1, 11))
			require.ErrorIs(t, s.SakeDeleteRecord(ctx, 1000, "scores", id1, 11), storage.ErrNotFound)
			id3, err := s.SakeCreateRecord(ctx, 1000, "scores", 11, nil)
			require.NoError(t, err)
			require.EqualValues(t, 3, id3, "IDs are not reused")
		})
	}
}

func TestSakeFiles(t *testing.T) {
	for name, s := range sakeStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			id, err := s.SakePutFile(ctx, 2110, 11, "MPStorage", []byte("one"))
			require.NoError(t, err)
			require.EqualValues(t, 1, id)
			again, err := s.SakePutFile(ctx, 2110, 11, "MPStorage", []byte("two"))
			require.NoError(t, err)
			require.Equal(t, id, again)
			second, err := s.SakePutFile(ctx, 2110, 12, "MPStorage", []byte("three"))
			require.NoError(t, err)
			require.EqualValues(t, 2, second)
			f, err := s.SakeFile(ctx, 2110, 11, id)
			require.NoError(t, err)
			require.Equal(t, "two", string(f.Data))
			require.Equal(t, "MPStorage", f.Name)
			_, err = s.SakeFile(ctx, 2110, 12, id)
			require.ErrorIs(t, err, storage.ErrNotFound)
		})
	}
}

func TestSakeCompetition(t *testing.T) {
	for name, s := range sakeStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			platform := 3
			require.NoError(t, s.CompetitionCreateSession(ctx, storage.CompetitionSession{CSID: "aaaaaaaaaaaaaaaaaaaaaaaa", GameID: 1000, ProfileID: 11, PlatformID: &platform}))
			require.ErrorIs(t, s.CompetitionCreateSession(ctx, storage.CompetitionSession{CSID: "aaaaaaaaaaaaaaaaaaaaaaaa", GameID: 1000, ProfileID: 11}), storage.ErrConflict)
			sess, err := s.CompetitionSession(ctx, "aaaaaaaaaaaaaaaaaaaaaaaa")
			require.NoError(t, err)
			require.Equal(t, 3, *sess.PlatformID)

			ccid, err := s.CompetitionSetIntention(ctx, "aaaaaaaaaaaaaaaaaaaaaaaa", 1000, 11, 0, "cccccccccccccccccccccc01")
			require.NoError(t, err)
			require.Equal(t, "cccccccccccccccccccccc01", ccid)
			ccid, err = s.CompetitionSetIntention(ctx, "aaaaaaaaaaaaaaaaaaaaaaaa", 1000, 11, 1, "cccccccccccccccccccccc02")
			require.NoError(t, err)
			require.Equal(t, "cccccccccccccccccccccc01", ccid, "an existing intention keeps its ID")

			report := json.RawMessage(`{"game_keys":{"1":5}}`)
			require.NoError(t, s.CompetitionSubmitReport(ctx, storage.CompetitionReport{CSID: "aaaaaaaaaaaaaaaaaaaaaaaa", CCID: ccid, ProfileID: 11, GameID: 1000, Authoritative: 1, Report: report}))
			require.ErrorIs(t, s.CompetitionSubmitReport(ctx, storage.CompetitionReport{CSID: "bbbbbbbbbbbbbbbbbbbbbbbb", Report: report}), storage.ErrNotFound)
			reps, err := s.CompetitionReports(ctx, "aaaaaaaaaaaaaaaaaaaaaaaa")
			require.NoError(t, err)
			require.Len(t, reps, 1)
			require.JSONEq(t, string(report), string(reps[0].Report))
			require.Equal(t, 1, reps[0].Authoritative)
		})
	}
}

func TestSakeStatsPages(t *testing.T) {
	for name, s := range sakeStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			_, err := s.PlayerProgress(ctx, 1324, 11, "player_info")
			require.ErrorIs(t, err, storage.ErrNotFound)
			// Key order is kept: zeta before alpha.
			require.NoError(t, s.PutPlayerProgress(ctx, storage.PlayerProgressPage{GameID: 1324, ProfileID: 11, PageKey: "player_info", Data: json.RawMessage(`{"zeta":1,"alpha":2}`)}))
			p, err := s.PlayerProgress(ctx, 1324, 11, "player_info")
			require.NoError(t, err)
			require.Equal(t, `{"zeta":1,"alpha":2}`, string(p.Data))

			require.NoError(t, s.UpdatePlayerProgress(ctx, 1324, 12, "awards", func(old json.RawMessage) (json.RawMessage, error) {
				require.Nil(t, old)
				return json.RawMessage(`[1]`), nil
			}))
			require.NoError(t, s.UpdatePlayerProgress(ctx, 1324, 12, "awards", func(old json.RawMessage) (json.RawMessage, error) {
				require.Equal(t, `[1]`, string(old))
				return json.RawMessage(`[1,2]`), nil
			}))
			require.NoError(t, s.UpdatePlayerProgress(ctx, 1324, 13, "awards", func(old json.RawMessage) (json.RawMessage, error) { return nil, nil }))
			_, err = s.PlayerProgress(ctx, 1324, 13, "awards")
			require.ErrorIs(t, err, storage.ErrNotFound, "a nil update writes nothing")
			require.ErrorIs(t, s.PutPlayerProgress(ctx, storage.PlayerProgressPage{GameID: 1, ProfileID: 1, PageKey: "x", Data: json.RawMessage(`{`)}), storage.ErrInvalid)

			pages, err := s.PlayerProgressPages(ctx, 1324, "awards")
			require.NoError(t, err)
			require.Len(t, pages, 1)
			require.Equal(t, `[1,2]`, string(pages[0].Data))
			pages, err = s.PlayerProgressPages(ctx, 1324, "")
			require.NoError(t, err)
			require.Len(t, pages, 2)

			_, err = s.Leaderboard(ctx, 1324, "settings")
			require.ErrorIs(t, err, storage.ErrNotFound)
			when := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC)
			require.NoError(t, s.PutLeaderboard(ctx, storage.Leaderboard{GameID: 1324, BaseKey: "settings", Data: json.RawMessage(`[{"b":1,"a":2}]`), Modified: when}))
			lb, err := s.Leaderboard(ctx, 1324, "settings")
			require.NoError(t, err)
			require.Equal(t, `[{"b":1,"a":2}]`, string(lb.Data))
			require.True(t, when.Equal(lb.Modified))
		})
	}
}

func TestSakeArcade(t *testing.T) {
	for name, s := range sakeStores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			when := time.Date(2021, 7, 11, 14, 38, 25, 0, time.UTC)
			cat := storage.GSACatalog{
				Services:   []storage.GSAService{{ID: 2, Name: "synthgame", Keys: "fullname=Synthetic\n", Modified: when, Active: true}},
				Files:      []storage.GSAFile{{ID: 5, ServiceID: 2, Name: "service_tab.png", FSVID: 8287, Num1: 0, Num2: 2, Modified: when, Active: true}},
				Detections: []storage.GSADetection{{ID: 7, ServiceID: 2, Keys: "findexename=synth.exe\n", Modified: when}},
				Visible:    []storage.GSAVisibility{{ServiceID: 2, ProductID: 60}},
			}
			require.NoError(t, s.GSAReplaceCatalog(ctx, cat))
			require.NoError(t, s.GSAReplaceCatalog(ctx, cat), "replacing is idempotent")
			got, err := s.GSACatalog(ctx)
			require.NoError(t, err)
			require.Len(t, got.Services, 1)
			require.Equal(t, "synthgame", got.Services[0].Name)
			require.True(t, when.Equal(got.Files[0].Modified))
			require.Equal(t, cat.Visible, got.Visible)

			require.NoError(t, s.GSAPutUserImage(ctx, storage.GSAUserImage{ProfileID: 11, PicNum: 1, FakePath: "0/0/11/01001", Data: []byte("a")}))
			require.NoError(t, s.GSAPutUserImage(ctx, storage.GSAUserImage{ProfileID: 11, PicNum: 1, FakePath: "0/0/11/01001", Data: []byte("b")}))
			img, err := s.GSAUserImage(ctx, "0/0/11/01001", false)
			require.NoError(t, err)
			require.Equal(t, "b", string(img))
			_, err = s.GSAUserImage(ctx, "0/0/11/01001", true)
			require.ErrorIs(t, err, storage.ErrNotFound)

			require.NoError(t, s.GSAPutUserFile(ctx, storage.GSAUserFile{ProfileID: 11, Name: "notes.txt", FakePath: "0/0/11/notes.txt", Data: []byte("hi")}))
			data, err := s.GSAUserFile(ctx, "0/0/11/notes.txt")
			require.NoError(t, err)
			require.Equal(t, "hi", string(data))
			_, err = s.GSAUserFile(ctx, "0/0/12/notes.txt")
			require.ErrorIs(t, err, storage.ErrNotFound)
		})
	}
}
