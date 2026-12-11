// Package cdkey is the GameSpy CD key server on UDP 29910: game servers
// forward each joining client's key response and get \uok\ back.
// docs/services/cdkey.md describes it.
package cdkey

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/gsxor"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/kv"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
)

// Port is the well-known CD key UDP port.
const Port = 29910

// hashLen is the MD5 hex prefix of a client response: the key's hash.
const hashLen = 32

// RejectMessage is the \errmsg\ of an \unok\ reply (Enforce only).
const RejectMessage = "Invalid CD Key"

// Store is the storage the service uses when Enforce is set.
type Store interface {
	CDKeyRule(ctx context.Context, gameID int) (bool, error)
	CDKeyByHash(ctx context.Context, gameID int, hash string) (storage.CDKey, error)
}

// Deps are the service's collaborators; Store is needed only for Enforce.
type Deps struct {
	Store Store
}

// Options are the service's settings.
type Options struct {
	// Enforce refuses keys the CD key store does not know for games whose
	// rule fails unknown keys. Off (upstream): every key is accepted.
	Enforce bool
}

// Service is the CD key service of one runtime.
type Service struct {
	rt   *service.Runtime
	deps Deps
	opts Options
}

// New returns the service.
func New(rt *service.Runtime, deps Deps, opts Options) *Service {
	return &Service{rt: rt, deps: deps, opts: opts}
}

// Name is the listener's name.
func (c *Service) Name() string { return "cdkey" }

// Handle is the service's UDPHandler.
func (c *Service) Handle(ctx context.Context, d service.Datagram) error {
	data := append([]byte(nil), d.Data...)
	gsxor.XOR(data, gsxor.GameSpy)
	m := kv.Parse(string(data))
	log := c.rt.Log.With("ip", d.From.Addr().String(), "port", int(d.From.Port()))
	cmd := m.Command()
	switch cmd {
	case "auth":
		return c.auth(ctx, d, m, log)
	case "resp", "ka", "disc", "uon", "uoff":
		log.Debug("cd key message ignored", "listener", c.Name(), "command", cmd)
		return nil
	default:
		return errors.New("unknown command")
	}
}

// auth answers \auth\\pid\..\ch\..\resp\..\ip\..\skey\.. with
// \uok\\cd\<hash>\skey\<skey>.
func (c *Service) auth(ctx context.Context, d service.Datagram, m kv.Message, log *slog.Logger) error {
	hash := m.Value("resp")
	if len(hash) > hashLen {
		hash = hash[:hashLen]
	}
	skey := strconv.Itoa(atoi(m.Value("skey")))
	pid := atoi(m.Value("pid"))
	ok := true
	if c.opts.Enforce {
		var err error
		ok, err = c.known(ctx, pid, hash)
		if err != nil {
			return err
		}
	}
	reply := `\uok\\cd\` + hash + `\skey\` + skey
	if !ok {
		reply = `\unok\\cd\` + hash + `\skey\` + skey + `\errmsg\` + RejectMessage
	}
	log.Info("cd key checked", "listener", c.Name(), "game_id", pid, "accepted", ok)
	return d.Reply(gsxor.Encode(reply, gsxor.GameSpy))
}

// known applies the game's rule; an unknown game passes.
func (c *Service) known(ctx context.Context, gameID int, hash string) (bool, error) {
	if c.deps.Store == nil {
		return true, nil
	}
	if _, ok := c.rt.Catalog.ByID(gameID); !ok {
		return true, nil
	}
	ok := true
	err := c.rt.Unlocked(ctx, func(ctx context.Context) error {
		fail, err := c.deps.Store.CDKeyRule(ctx, gameID)
		if err != nil || !fail {
			return err
		}
		_, err = c.deps.Store.CDKeyByHash(ctx, gameID, hash)
		if errors.Is(err, storage.ErrNotFound) {
			ok = false
			return nil
		}
		return err
	})
	return ok, err
}

// atoi is C atoi on a 32-bit int, as upstream's KVReader::GetValueInt.
func atoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\v\f\r")
	neg := false
	if s != "" && (s[0] == '-' || s[0] == '+') {
		neg = s[0] == '-'
		s = s[1:]
	}
	var n int64
	for i := 0; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		if n < 1<<58 {
			n = n*10 + int64(s[i]-'0')
		}
	}
	if neg {
		n = -n
	}
	return int(int32(n))
}
