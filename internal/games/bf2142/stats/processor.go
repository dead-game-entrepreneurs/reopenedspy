// Package stats is Battlefield 2142's stats: the snapshot processor and the
// stella stats site (docs/games/bf2142/stats.md).
package stats

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/jsvalue"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// GameID is BF2142's gstats game ("stella" in the catalog).
const GameID = 1324

// Snapshot is a gstats game snapshot as the persist domain stores it.
type Snapshot struct {
	ID        string
	GameID    int
	ProfileID int64
	Updates   []SnapshotUpdate
}

// SnapshotUpdate is one updgame of a snapshot: the server's key/values.
type SnapshotUpdate struct {
	Complete bool
	Data     map[string]string
}

// Snapshots lists completed snapshots for processing (the gstats agent).
type Snapshots interface {
	// PendingSnapshots returns up to limit unprocessed snapshots of gameID
	// whose last update was complete, oldest first.
	PendingSnapshots(ctx context.Context, gameID, limit int) ([]Snapshot, error)
	// MarkSnapshotProcessed excludes a snapshot from PendingSnapshots.
	MarkSnapshotProcessed(ctx context.Context, id string) error
}

// Pages stores player pages (storage.Sake satisfies it).
type Pages interface {
	PutPlayerProgress(ctx context.Context, p storage.PlayerProgressPage) error
	UpdatePlayerProgress(ctx context.Context, gameID int, profileID int64, pageKey string, update func(old json.RawMessage) (json.RawMessage, error)) error
}

// ProcessorDeps are the processor's dependencies.
type ProcessorDeps struct {
	Snapshots Snapshots
	Pages     Pages
}

// ProcessorOptions configure the processor.
type ProcessorOptions struct {
	// GameID defaults to GameID; PollInterval to 30s; Batch to 50.
	GameID       int
	PollInterval time.Duration
	Batch        int
	Now          func() time.Time
}

// Processor applies snapshots to player pages (SnapshotProcessor.cs).
type Processor struct {
	log  *slog.Logger
	deps ProcessorDeps
	opts ProcessorOptions
}

// NewProcessor returns a processor.
func NewProcessor(log *slog.Logger, deps ProcessorDeps, opts ProcessorOptions) *Processor {
	if opts.GameID == 0 {
		opts.GameID = GameID
	}
	if opts.PollInterval == 0 {
		opts.PollInterval = 30 * time.Second
	}
	if opts.Batch == 0 {
		opts.Batch = 50
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if log == nil {
		log = slog.Default()
	}
	return &Processor{log: log.With("component", "bf2142-stats"), deps: deps, opts: opts}
}

// Run processes pending snapshots every PollInterval until ctx ends.
func (p *Processor) Run(ctx context.Context) error {
	t := time.NewTicker(p.opts.PollInterval)
	defer t.Stop()
	for {
		if _, err := p.ProcessPending(ctx); err != nil && ctx.Err() == nil {
			p.log.Warn("snapshot processing failed", "error", err.Error())
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
}

// ProcessPending processes one batch and returns how many were processed.
func (p *Processor) ProcessPending(ctx context.Context) (int, error) {
	snaps, err := p.deps.Snapshots.PendingSnapshots(ctx, p.opts.GameID, p.opts.Batch)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, s := range snaps {
		if err := p.ProcessSnapshot(ctx, s); err != nil {
			return n, err
		}
		if err := p.deps.Snapshots.MarkSnapshotProcessed(ctx, s.ID); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// ProcessSnapshot applies every update of a snapshot.
func (p *Processor) ProcessSnapshot(ctx context.Context, s Snapshot) error {
	for _, u := range s.Updates {
		game := ParseSnapshot(u.Data)
		day := game.Day(p.opts.Now())
		for _, pl := range game.Players {
			if pl.ProfileID() <= 0 {
				continue
			}
			if err := p.applyPlayer(ctx, game, pl, day); err != nil {
				return err
			}
			p.log.Info("bf2142 stats updated", "snapshot", s.ID, "profileid", pl.ProfileID(), "user", pl.Nick())
		}
	}
	return nil
}

// GameSnapshot is a parsed BF2142 snapshot (BF2142SnapshotConverter.cs).
type GameSnapshot struct {
	Props   map[string]string
	Players []*PlayerSnapshot
}

// PlayerSnapshot holds one player's keys by JSON name; vehicles and weapons
// hold v/w stats by ID.
type PlayerSnapshot struct {
	Index    int
	Values   map[string]any
	Vehicles map[int]map[string]any
	Weapons  map[int]map[string]any
}

// gameProps maps game keys and C# names to JSON names (GameProperties).
var gameProps = map[string]string{
	"hostname": "hostname", "mapname": "mapname", "m": "m", "map_index": "m", "maxplayers": "maxplayers",
	"gm": "gm", "gamemode": "gm", "win": "win", "winning_team": "win", "mapstart": "mapstart", "map_start_time": "mapstart",
	"mapend": "mapend", "map_end_time": "mapend", "v": "v", "version": "v", "pc": "pc", "numplayers": "pc",
	"rwa": "rwa", "EOF": "EOF", "got_EOF": "EOF",
}

var (
	playerKey  = regexp.MustCompile(`(?i)((?:\w|-)+)_(\d+)`)
	vehicleKey = regexp.MustCompile(`v(\w+)-(\d+)_(\d+)`)
	weaponKey  = regexp.MustCompile(`w(\w+)-(\d+)_(\d+)`)
)

func fieldByName(fields []field, name string) *field {
	for i := range fields {
		if fields[i].JSON == name || fields[i].Name == name {
			return &fields[i]
		}
	}
	return nil
}

// parseValue reads a snapshot string as the field's C# type; ok is false
// for values upstream's int.Parse/double.Parse rejected.
func parseValue(f *field, s string) (any, bool) {
	switch f.Kind {
	case kindString:
		return s, true
	case kindInt, kindNullableInt:
		n, err := strconv.ParseInt(strings.TrimSpace(s), 10, 32)
		return float64(n), err == nil
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return v, err == nil
}

// ParseSnapshot reads a snapshot's keys; unknown keys and bad values are
// skipped (upstream failed the whole snapshot).
func ParseSnapshot(data map[string]string) *GameSnapshot {
	g := &GameSnapshot{Props: map[string]string{}}
	players := map[int]*PlayerSnapshot{}
	get := func(i int) *PlayerSnapshot {
		if pl, ok := players[i]; ok {
			return pl
		}
		pl := &PlayerSnapshot{Index: i, Values: map[string]any{}, Vehicles: map[int]map[string]any{}, Weapons: map[int]map[string]any{}}
		players[i] = pl
		return pl
	}
	for key, value := range data {
		m := playerKey.FindStringSubmatch(key)
		if m == nil {
			if name, ok := gameProps[key]; ok {
				g.Props[name] = value
			}
			continue
		}
		idx, err := strconv.Atoi(m[2])
		if err != nil {
			continue
		}
		if vm := vehicleKey.FindStringSubmatch(key); vm != nil {
			id, _ := strconv.Atoi(vm[2])
			if f := fieldByName(vehicleFields, vm[1]); f != nil && id < VehicleCount {
				if v, ok := parseValue(f, value); ok {
					pl := get(idx)
					if pl.Vehicles[id] == nil {
						pl.Vehicles[id] = map[string]any{}
					}
					pl.Vehicles[id][f.JSON] = v
				}
			}
			continue
		}
		if wm := weaponKey.FindStringSubmatch(key); wm != nil {
			id, _ := strconv.Atoi(wm[2])
			if f := fieldByName(weaponFields, wm[1]); f != nil && id < WeaponCount {
				if v, ok := parseValue(f, value); ok {
					pl := get(idx)
					if pl.Weapons[id] == nil {
						pl.Weapons[id] = map[string]any{}
					}
					pl.Weapons[id][f.JSON] = v
				}
			}
			continue
		}
		if f := fieldByName(playerFields, m[1]); f != nil {
			if v, ok := parseValue(f, value); ok {
				get(idx).Values[f.JSON] = v
			}
		}
	}
	for _, pl := range players {
		g.Players = append(g.Players, pl)
	}
	slices.SortFunc(g.Players, func(a, b *PlayerSnapshot) int { return a.Index - b.Index })
	return g
}

func (g *GameSnapshot) intProp(name string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(g.Props[name]))
	return n
}

// Day is GetDateFromRecord: midnight (UTC) of the map's end, in Unix
// seconds; snapshots without mapend use now.
func (g *GameSnapshot) Day(now time.Time) int64 {
	t := now.UTC()
	if v, err := strconv.ParseFloat(strings.TrimSpace(g.Props["mapend"]), 64); err == nil && !math.IsNaN(v) && !math.IsInf(v, 0) {
		t = time.UnixMilli(int64(v * 1000)).UTC()
	}
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC).Unix()
}

// ProfileID is the player's pid.
func (pl *PlayerSnapshot) ProfileID() int64 {
	v, _ := pl.Values["pid"].(float64)
	return int64(v)
}

// Nick is the player's nick.
func (pl *PlayerSnapshot) Nick() string {
	s, _ := pl.Values["nick"].(string)
	return s
}

// value is a field's value as the C# property held it: the snapshot's,
// the constant getter's, 0 for missing numbers, nil for missing nullables.
func (pl *PlayerSnapshot) value(f *field, values map[string]any) any {
	if f.Const != nil {
		return *f.Const
	}
	if v, ok := values[f.JSON]; ok {
		return v
	}
	switch f.Kind {
	case kindInt, kindDouble:
		return 0.0
	}
	return nil
}

func (pl *PlayerSnapshot) number(name string) float64 {
	v, _ := pl.value(fieldByName(playerFields, name), pl.Values).(float64)
	return v
}

// storeValue is HandleProperty's conversion: ToString, then int, double or string.
func storeValue(v any) any {
	switch t := v.(type) {
	case float64:
		return t
	case string:
		if n, err := strconv.ParseInt(strings.TrimSpace(t), 10, 32); err == nil {
			return float64(n)
		}
		if f, err := strconv.ParseFloat(strings.TrimSpace(t), 64); err == nil {
			return f
		}
		return t
	}
	return v
}

// each visits the player's fields with handler h, including the v/w stats
// of vehicles and weapons present in the snapshot.
func (pl *PlayerSnapshot) each(h handler, visit func(key string, v any)) {
	for i := range playerFields {
		f := &playerFields[i]
		if f.Handler == h {
			if v := pl.value(f, pl.Values); v != nil {
				visit(f.JSON, v)
			}
		}
	}
	for _, id := range sortedKeys(pl.Vehicles) {
		for i := range vehicleFields {
			if f := &vehicleFields[i]; f.Handler == h {
				if v := pl.value(f, pl.Vehicles[id]); v != nil {
					visit("v"+f.JSON+"-"+strconv.Itoa(id), v)
				}
			}
		}
	}
	for _, id := range sortedKeys(pl.Weapons) {
		for i := range weaponFields {
			if f := &weaponFields[i]; f.Handler == h {
				if v := pl.value(f, pl.Weapons[id]); v != nil {
					visit("w"+f.JSON+"-"+strconv.Itoa(id), v)
				}
			}
		}
	}
}

func sortedKeys(m map[int]map[string]any) []int {
	keys := make([]int, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// Page keys.
const (
	BasePage     = "player_info"
	progressPage = "player_progress_"
)

func (p *Processor) applyPlayer(ctx context.Context, g *GameSnapshot, pl *PlayerSnapshot, day int64) error {
	pid := pl.ProfileID()
	var info *jsvalue.Object
	err := p.deps.Pages.UpdatePlayerProgress(ctx, p.opts.GameID, pid, BasePage, func(old json.RawMessage) (json.RawMessage, error) {
		doc := jsvalue.NewObject()
		if old != nil {
			o, err := jsvalue.DecodeObject(old)
			if err != nil {
				return nil, err
			}
			if o != nil {
				doc = o
			}
		}
		applySnapshot(doc, g, pl, day)
		info = doc
		return doc.MarshalJSON()
	})
	if err != nil {
		return err
	}
	for _, page := range infoPages {
		out := projectPage(info, page)
		data, _ := out.MarshalJSON()
		if err := p.deps.Pages.PutPlayerProgress(ctx, storage.PlayerProgressPage{GameID: p.opts.GameID, ProfileID: pid, PageKey: BasePage + "_" + page, Data: data}); err != nil {
			return err
		}
	}
	for _, page := range progressPages {
		entry := progressEntry(info, page)
		if entry == nil {
			continue
		}
		entry.Set("date", float64(day))
		err := p.deps.Pages.UpdatePlayerProgress(ctx, p.opts.GameID, pid, progressPage+page, func(old json.RawMessage) (json.RawMessage, error) {
			return mergeProgress(old, entry, day)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// infoPages and progressPages are PlayerInfoOutputHandler's and
// PlayerProgress_Handlers' page lists.
var (
	infoPages     = []string{"base", "ply", "titan", "wrk", "com", "ovr", "comp", "veh", "wep"}
	progressPages = []string{"point", "score", "ttp", "role", "flag", "waccu", "wl", "twsc", "sup"}
)

// VehicleCount and WeaponCount bound vehicle and weapon IDs.
const (
	VehicleCount = 16
	WeaponCount  = 43
)

// applySnapshot runs PerformIncrements, PerformGreaterThans, PerformSets and
// PlayerInfo_ComputedHandler on the player_info document.
func applySnapshot(doc *jsvalue.Object, g *GameSnapshot, pl *PlayerSnapshot, day int64) {
	pl.each(handleIncrement, func(k string, v any) {
		n, ok := storeValue(v).(float64)
		if !ok {
			return
		}
		old, exists := doc.Get(k)
		if !exists || old == nil {
			doc.Set(k, n)
		} else if o, ok := old.(float64); ok {
			doc.Set(k, o+n)
		}
	})
	pl.each(handleMax, func(k string, v any) {
		v = storeValue(v)
		old, exists := doc.Get(k)
		if !exists || compareBSON(v, old) > 0 {
			doc.Set(k, v)
		}
	})
	pl.each(handleSet, func(k string, v any) { doc.Set(k, storeValue(v)) })
	computePhase1(doc, g, pl, day)
	computed := map[string]any{"wlr": ratio(doc, "win", "los")}
	merge(doc, computed, []string{"wlr"})
}

type missing struct{}

func get(doc *jsvalue.Object, k string) any {
	v, ok := doc.Get(k)
	if !ok {
		return missing{}
	}
	return v
}

func ifNullZero(v any) any {
	switch v.(type) {
	case nil, missing:
		return 0.0
	}
	return v
}

// add is $add: null when an operand is null or missing or not a number.
func add(a, b any) any {
	x, ok1 := a.(float64)
	y, ok2 := b.(float64)
	if !ok1 || !ok2 {
		return nil
	}
	return x + y
}

// cond is {$cond: {if: {$gt: [a, b]}, then: a, else: b}}.
func greaterOf(a, b any) any {
	if compareBSON(a, b) > 0 {
		return a
	}
	return b
}

// ratio is {$cond: {if: {$gt: [den, 0]}, then: {$divide: [num, den]}, else: 0}}.
func ratio(doc *jsvalue.Object, num, den string) any {
	d := get(doc, den)
	if compareBSON(d, 0.0) <= 0 {
		return 0.0
	}
	x, ok1 := get(doc, num).(float64)
	y, ok2 := d.(float64)
	if !ok1 || !ok2 {
		return nil
	}
	return x / y
}

func computePhase1(doc *jsvalue.Object, g *GameSnapshot, pl *PlayerSnapshot, day int64) {
	computed := map[string]any{}
	var order []string
	set := func(k string, v any) {
		if _, ok := computed[k]; !ok {
			order = append(order, k)
		}
		computed[k] = v
	}
	gm := strconv.Itoa(g.intProp("gm"))
	team := int(pl.number("t"))
	score := pl.number("gsco")

	attp := "attp-0"
	if team == 2 {
		attp = "attp-1"
	}
	set(attp, add(ifNullZero(get(doc, attp)), 1.0))
	wl := "los"
	if team == g.intProp("win") {
		wl = "win"
	}
	set(wl, add(ifNullZero(get(doc, wl)), 1.0))
	// Upstream adds commander time to csgpm and commander score to ctgpm.
	set("csgpm-"+gm, add(ifNullZero(get(doc, "csgpm-"+gm)), pl.number("tac")))
	set("ctgpm-"+gm, add(get(doc, "ctgpm-"+gm), pl.number("cs")))
	set("kgpm-"+gm, add(ifNullZero(get(doc, "kgpm-"+gm)), 1.0))
	set("bksgpm-"+gm, greaterOf(score, get(doc, "bksgpm-"+gm)))
	set("brs", greaterOf(score, get(doc, "brs")))
	acdt := get(doc, "acdt")
	if _, isMissing := acdt.(missing); isMissing || acdt == nil {
		acdt = 99999999999.0
	}
	if compareBSON(float64(day), acdt) < 0 {
		acdt = float64(day)
	}
	set("acdt", acdt)
	set("lgdt", greaterOf(float64(day), get(doc, "lgdt")))
	set("kdr", ratio(doc, "klls", "dths"))
	set("ovaccu", ratio(doc, "toth", "tots"))
	for id := range VehicleCount {
		s := strconv.Itoa(id)
		set("vkdr-"+s, ratio(doc, "vkls-"+s, "vdths-"+s))
	}
	for id := range WeaponCount {
		s := strconv.Itoa(id)
		set("wkdr-"+s, ratio(doc, "wkls-"+s, "wdths-"+s))
	}
	for id := range WeaponCount {
		s := strconv.Itoa(id)
		set("waccu-"+s, ratio(doc, "wbh-"+s, "wbf-"+s))
	}
	merge(doc, computed, order)
}

// merge is $mergeObjects of data and computed: missing results are left out.
func merge(doc *jsvalue.Object, computed map[string]any, order []string) {
	for _, k := range order {
		if _, isMissing := computed[k].(missing); !isMissing {
			doc.Set(k, computed[k])
		}
	}
}

// compareBSON orders values as MongoDB compares them (missing < null <
// numbers < strings < documents < arrays < booleans).
func compareBSON(a, b any) int {
	rank := func(v any) int {
		switch v.(type) {
		case missing:
			return 0
		case nil:
			return 1
		case float64:
			return 2
		case string:
			return 3
		case *jsvalue.Object:
			return 4
		case []any:
			return 5
		case bool:
			return 8
		}
		return 1
	}
	ra, rb := rank(a), rank(b)
	if ra != rb {
		return ra - rb
	}
	switch x := a.(type) {
	case float64:
		y := b.(float64)
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
	case string:
		return strings.Compare(x, b.(string))
	case bool:
		if y := b.(bool); x != y {
			if !x {
				return -1
			}
			return 1
		}
	}
	return 0
}

// pageFields is the set of player_info keys a page shows.
func pageFields(page string) map[string]bool {
	out := map[string]bool{}
	for _, f := range playerFields {
		if slices.Contains(f.Pages, page) {
			out[f.JSON] = true
		}
	}
	for _, f := range vehicleFields {
		if slices.Contains(f.Pages, page) {
			for id := range VehicleCount {
				out["v"+f.JSON+"-"+strconv.Itoa(id)] = true
			}
		}
	}
	for _, f := range weaponFields {
		if slices.Contains(f.Pages, page) {
			for id := range WeaponCount {
				out["w"+f.JSON+"-"+strconv.Itoa(id)] = true
			}
		}
	}
	return out
}

func projectPage(info *jsvalue.Object, page string) *jsvalue.Object {
	keep := pageFields(page)
	out := jsvalue.NewObject()
	for _, k := range info.Keys() {
		if keep[k] {
			v, _ := info.Get(k)
			out.Set(k, v)
		}
	}
	return out
}

// progressEntry reads a progress page's variables from player_info as the
// C# deserialization did (missing numbers 0, missing nullables left out).
func progressEntry(info *jsvalue.Object, page string) *jsvalue.Object {
	out := jsvalue.NewObject()
	for i := range playerFields {
		f := &playerFields[i]
		for _, pv := range f.Progress {
			if pv[0] != page {
				continue
			}
			v, ok := info.Get(f.JSON)
			if !ok || v == nil {
				if f.Kind == kindInt || f.Kind == kindDouble {
					out.Set(pv[1], 0.0)
				}
				continue
			}
			if v = storeValue(v); v != nil {
				out.Set(pv[1], v)
			}
		}
	}
	if out.Len() == 0 {
		return nil
	}
	return out
}

// MaxProgressEntries is the number of days a progress page keeps.
const MaxProgressEntries = 25

// mergeProgress sets the day's entry (upstream added the totals to an
// existing day's entry), newest first, keeping MaxProgressEntries days.
func mergeProgress(old json.RawMessage, entry *jsvalue.Object, day int64) (json.RawMessage, error) {
	var list []any
	if old != nil {
		v, err := jsvalue.Decode(old)
		if err != nil {
			return nil, err
		}
		arr, ok := v.([]any)
		if !ok && v != nil {
			return nil, errors.New("bf2142 stats: progress page is not a list")
		}
		list = arr
	}
	replaced := false
	for i, e := range list {
		if d, ok := jsvalue.Get(e, "date").(float64); ok && int64(d) == day {
			o := e.(*jsvalue.Object).Clone()
			for _, k := range entry.Keys() {
				v, _ := entry.Get(k)
				o.Set(k, v)
			}
			list[i] = o
			replaced = true
			break
		}
	}
	if !replaced {
		list = append(list, entry)
	}
	slices.SortStableFunc(list, func(a, b any) int {
		return -compareBSON(jsvalue.Get(a, "date"), jsvalue.Get(b, "date"))
	})
	list = list[:min(len(list), MaxProgressEntries)]
	return jsvalue.Encode(list)
}
