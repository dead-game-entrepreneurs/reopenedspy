package storage

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"
	"sync"
	"time"
)

type sakeTableKey struct {
	game  int
	table string
}

type sakeRecordKey struct {
	game   int
	table  string
	record int64
}

type sakeFileKey struct {
	game  int
	owner int64
	name  string
}

type sakeProgressKey struct {
	game    int
	profile int64
	page    string
}

type sakeLeaderboardKey struct {
	game int
	key  string
}

type gsaImageKey struct {
	profile int64
	picnum  int
	icon    bool
}

type gsaFileKey struct {
	profile int64
	name    string
}

// memSake is Memory's sake domain.
type memSake struct {
	mu          sync.Mutex
	tables      map[sakeTableKey]int64
	records     map[sakeRecordKey]*SakeRecord
	ratings     map[sakeRecordKey]map[int64]int
	fileIDs     map[int]int64
	files       map[sakeFileKey]*SakeFile
	sessions    map[string]CompetitionSession
	intentions  map[string]string // gameid/profile/csid -> ccid
	ccids       map[string]bool
	reports     map[string][]CompetitionReport
	progress    map[sakeProgressKey]PlayerProgressPage
	leaderboard map[sakeLeaderboardKey]Leaderboard
	catalog     GSACatalog
	images      map[gsaImageKey]GSAUserImage
	userFiles   map[gsaFileKey]GSAUserFile
}

func newMemSake() *memSake {
	return &memSake{
		tables: map[sakeTableKey]int64{}, records: map[sakeRecordKey]*SakeRecord{},
		ratings: map[sakeRecordKey]map[int64]int{}, fileIDs: map[int]int64{}, files: map[sakeFileKey]*SakeFile{},
		sessions: map[string]CompetitionSession{}, intentions: map[string]string{}, ccids: map[string]bool{},
		reports: map[string][]CompetitionReport{}, progress: map[sakeProgressKey]PlayerProgressPage{},
		leaderboard: map[sakeLeaderboardKey]Leaderboard{}, images: map[gsaImageKey]GSAUserImage{},
		userFiles: map[gsaFileKey]GSAUserFile{},
	}
}

func (m *memSake) SakeCreateRecord(ctx context.Context, gameID int, table string, ownerID int64, fields map[string]SakeField) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	tk := sakeTableKey{gameID, table}
	m.tables[tk]++
	id := m.tables[tk]
	now := time.Now().UTC()
	m.records[sakeRecordKey{gameID, table, id}] = &SakeRecord{
		GameID: gameID, Table: table, RecordID: id, OwnerID: ownerID, Fields: maps.Clone(fields), Created: now, Updated: now,
	}
	return id, nil
}

func (m *memSake) SakeUpdateRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64, fields map[string]SakeField) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.records[sakeRecordKey{gameID, table, recordID}]
	if !ok || r.OwnerID != ownerID {
		return ErrNotFound
	}
	if r.Fields == nil {
		r.Fields = map[string]SakeField{}
	}
	maps.Copy(r.Fields, fields)
	r.Updated = time.Now().UTC()
	return nil
}

func (m *memSake) SakeDeleteRecord(ctx context.Context, gameID int, table string, recordID, ownerID int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := sakeRecordKey{gameID, table, recordID}
	r, ok := m.records[k]
	if !ok || r.OwnerID != ownerID {
		return ErrNotFound
	}
	delete(m.records, k)
	delete(m.ratings, k)
	return nil
}

func (m *memSake) SakeTableExists(ctx context.Context, gameID int, table string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.tables[sakeTableKey{gameID, table}]
	return ok, nil
}

func (m *memSake) recordCopy(k sakeRecordKey, rater int64) SakeRecord {
	r := *m.records[k]
	r.Fields = maps.Clone(r.Fields)
	sum := 0
	for _, v := range m.ratings[k] {
		sum += v
	}
	r.NumRatings = len(m.ratings[k])
	if r.NumRatings > 0 {
		r.AverageRating = float64(sum) / float64(r.NumRatings)
	}
	if rater != 0 {
		r.MyRating = m.ratings[k][rater]
	}
	return r
}

func (m *memSake) SakeRecords(ctx context.Context, q SakeRecordQuery) ([]SakeRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []SakeRecord
	for k, r := range m.records {
		if k.game != q.GameID || k.table != q.Table {
			continue
		}
		if len(q.OwnerIDs) > 0 && !slices.Contains(q.OwnerIDs, r.OwnerID) {
			continue
		}
		if len(q.RecordIDs) > 0 && !slices.Contains(q.RecordIDs, r.RecordID) {
			continue
		}
		out = append(out, m.recordCopy(k, q.RaterID))
	}
	slices.SortFunc(out, func(a, b SakeRecord) int { return cmp.Compare(a.RecordID, b.RecordID) })
	return out, nil
}

func (m *memSake) SakeRateRecord(ctx context.Context, gameID int, table string, recordID, raterID int64, rating int) (SakeRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := sakeRecordKey{gameID, table, recordID}
	if _, ok := m.records[k]; !ok {
		return SakeRecord{}, ErrNotFound
	}
	if m.ratings[k] == nil {
		m.ratings[k] = map[int64]int{}
	}
	m.ratings[k][raterID] = rating
	return m.recordCopy(k, raterID), nil
}

func (m *memSake) SakePutFile(ctx context.Context, gameID int, ownerID int64, name string, data []byte) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := sakeFileKey{gameID, ownerID, name}
	now := time.Now().UTC()
	if f, ok := m.files[k]; ok {
		f.Data = bytes.Clone(data)
		f.Updated = now
		return f.FileID, nil
	}
	m.fileIDs[gameID]++
	id := m.fileIDs[gameID]
	m.files[k] = &SakeFile{GameID: gameID, FileID: id, OwnerID: ownerID, Name: name, Data: bytes.Clone(data), Created: now, Updated: now}
	return id, nil
}

func (m *memSake) SakeFile(ctx context.Context, gameID int, ownerID, fileID int64) (SakeFile, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, f := range m.files {
		if f.GameID == gameID && f.OwnerID == ownerID && f.FileID == fileID {
			out := *f
			out.Data = bytes.Clone(f.Data)
			return out, nil
		}
	}
	return SakeFile{}, ErrNotFound
}

func sakeIntentionKey(csid string, gameID int, profileID int64) string {
	b, _ := json.Marshal([]any{gameID, profileID, csid})
	return string(b)
}

func (m *memSake) CompetitionCreateSession(ctx context.Context, s CompetitionSession) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[s.CSID]; ok {
		return ErrConflict
	}
	if s.Created.IsZero() {
		s.Created = time.Now().UTC()
	}
	if s.PlatformID != nil {
		p := *s.PlatformID
		s.PlatformID = &p
	}
	m.sessions[s.CSID] = s
	return nil
}

func (m *memSake) CompetitionSetIntention(ctx context.Context, csid string, gameID int, profileID int64, authoritative int, newCCID string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := sakeIntentionKey(csid, gameID, profileID)
	if ccid, ok := m.intentions[k]; ok {
		return ccid, nil
	}
	if m.ccids[newCCID] {
		return "", ErrConflict
	}
	m.intentions[k] = newCCID
	m.ccids[newCCID] = true
	return newCCID, nil
}

func (m *memSake) CompetitionSubmitReport(ctx context.Context, r CompetitionReport) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.sessions[r.CSID]; !ok {
		return ErrNotFound
	}
	if r.Created.IsZero() {
		r.Created = time.Now().UTC()
	}
	r.Report = bytes.Clone(r.Report)
	m.reports[r.CSID] = append(m.reports[r.CSID], r)
	return nil
}

func (m *memSake) CompetitionSession(ctx context.Context, csid string) (CompetitionSession, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[csid]
	if !ok {
		return CompetitionSession{}, ErrNotFound
	}
	return s, nil
}

func (m *memSake) CompetitionReports(ctx context.Context, csid string) ([]CompetitionReport, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.reports[csid]), nil
}

func (m *memSake) PlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string) (PlayerProgressPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.progress[sakeProgressKey{gameID, profileID, pageKey}]
	if !ok {
		return PlayerProgressPage{}, ErrNotFound
	}
	p.Data = bytes.Clone(p.Data)
	return p, nil
}

func (m *memSake) PlayerProgressPages(ctx context.Context, gameID int, pageKey string) ([]PlayerProgressPage, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []PlayerProgressPage
	for k, p := range m.progress {
		if k.game == gameID && (pageKey == "" || k.page == pageKey) {
			p.Data = bytes.Clone(p.Data)
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b PlayerProgressPage) int {
		if c := cmp.Compare(a.ProfileID, b.ProfileID); c != 0 {
			return c
		}
		return cmp.Compare(a.PageKey, b.PageKey)
	})
	return out, nil
}

func sakeValidJSON(data json.RawMessage) error {
	if !json.Valid(data) {
		return ErrInvalid
	}
	return nil
}

func (m *memSake) PutPlayerProgress(ctx context.Context, p PlayerProgressPage) error {
	if err := sakeValidJSON(p.Data); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	p.Data = bytes.Clone(p.Data)
	p.Modified = time.Now().UTC()
	m.progress[sakeProgressKey{p.GameID, p.ProfileID, p.PageKey}] = p
	return nil
}

func (m *memSake) UpdatePlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string, update func(old json.RawMessage) (json.RawMessage, error)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := sakeProgressKey{gameID, profileID, pageKey}
	var old json.RawMessage
	if p, ok := m.progress[k]; ok {
		old = bytes.Clone(p.Data)
	}
	data, err := update(old)
	if err != nil || data == nil {
		return err
	}
	if err := sakeValidJSON(data); err != nil {
		return err
	}
	m.progress[k] = PlayerProgressPage{GameID: gameID, ProfileID: profileID, PageKey: pageKey, Data: bytes.Clone(data), Modified: time.Now().UTC()}
	return nil
}

func (m *memSake) Leaderboard(ctx context.Context, gameID int, baseKey string) (Leaderboard, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.leaderboard[sakeLeaderboardKey{gameID, baseKey}]
	if !ok {
		return Leaderboard{}, ErrNotFound
	}
	l.Data = bytes.Clone(l.Data)
	return l, nil
}

func (m *memSake) PutLeaderboard(ctx context.Context, l Leaderboard) error {
	if err := sakeValidJSON(l.Data); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l.Data = bytes.Clone(l.Data)
	if l.Modified.IsZero() {
		l.Modified = time.Now().UTC()
	}
	m.leaderboard[sakeLeaderboardKey{l.GameID, l.BaseKey}] = l
	return nil
}

func (m *memSake) GSACatalog(ctx context.Context) (GSACatalog, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return GSACatalog{
		Services: slices.Clone(m.catalog.Services), Files: slices.Clone(m.catalog.Files),
		Detections: slices.Clone(m.catalog.Detections), Visible: slices.Clone(m.catalog.Visible),
	}, nil
}

func (m *memSake) GSAReplaceCatalog(ctx context.Context, c GSACatalog) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.catalog = GSACatalog{
		Services: slices.Clone(c.Services), Files: slices.Clone(c.Files),
		Detections: slices.Clone(c.Detections), Visible: slices.Clone(c.Visible),
	}
	slices.SortFunc(m.catalog.Services, func(a, b GSAService) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(m.catalog.Files, func(a, b GSAFile) int { return cmp.Compare(a.ID, b.ID) })
	slices.SortFunc(m.catalog.Detections, func(a, b GSADetection) int { return cmp.Compare(a.ID, b.ID) })
	return nil
}

func (m *memSake) GSAPutUserImage(ctx context.Context, img GSAUserImage) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	img.Data = bytes.Clone(img.Data)
	m.images[gsaImageKey{img.ProfileID, img.PicNum, img.ChatIcon}] = img
	return nil
}

func (m *memSake) GSAUserImage(ctx context.Context, fakePath string, chatIcon bool) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found *GSAUserImage
	for k, img := range m.images {
		if img.FakePath == fakePath && img.ChatIcon == chatIcon {
			if found == nil || k.profile < found.ProfileID || (k.profile == found.ProfileID && k.picnum < found.PicNum) {
				found = &img
			}
		}
	}
	if found == nil {
		return nil, ErrNotFound
	}
	return bytes.Clone(found.Data), nil
}

func (m *memSake) GSAPutUserFile(ctx context.Context, f GSAUserFile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	f.Data = bytes.Clone(f.Data)
	m.userFiles[gsaFileKey{f.ProfileID, f.Name}] = f
	return nil
}

func (m *memSake) GSAUserFile(ctx context.Context, fakePath string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var found *GSAUserFile
	for _, f := range m.userFiles {
		if f.FakePath == fakePath && (found == nil || f.ProfileID < found.ProfileID || (f.ProfileID == found.ProfileID && f.Name < found.Name)) {
			found = &f
		}
	}
	if found == nil {
		return nil, ErrNotFound
	}
	return bytes.Clone(found.Data), nil
}
