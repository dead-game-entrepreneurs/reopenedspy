// Package commerce is the GameSpy CommerceService (Direct2Game store
// stubs), ported from OpenSpy webservices/CommerceService.
package commerce

import (
	"net/http"
	"strconv"
	"unicode/utf8"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/soapxml"
)

// NS is the response namespace.
const NS = "http://gamespy.net/commerce/"

// SOAP actions the service answers.
const (
	ActionStoreAvailability = `"http://gamespy.net/commerce/2009/02/CatalogService/GetStoreAvailability"`
	ActionPurchaseHistory   = `"http://gamespy.net/commerce/2009/02/PurchaseService/GetPurchaseHistory"`
)

// Options configure the service.
type Options struct {
	// StoreStatusID is GetStoreAvailability's storestatusid (default 10).
	StoreStatusID int
	// MaxBody limits request bodies (default 64 KiB).
	MaxBody int64
}

// Service is the CommerceService http.Handler.
type Service struct {
	rt   *service.Runtime
	opts Options
}

// New returns the service.
func New(rt *service.Runtime, opts Options) *Service {
	if opts.StoreStatusID == 0 {
		opts.StoreStatusID = 10
	}
	if opts.MaxBody == 0 {
		opts.MaxBody = 64 << 10
	}
	return &Service{rt: rt, opts: opts}
}

func (s *Service) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	action, ok := r.Header["Soapaction"]
	if !ok || len(action) == 0 {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	body, err := web.ReadBody(r, s.opts.MaxBody)
	if err != nil || !utf8.Valid(body) {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	if _, err := soapxml.Parse(soapxml.PS3Fix(body)); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	env, b := soapxml.NewEnvelope()
	switch action[0] {
	case ActionStoreAvailability:
		res := b.Add(NS, "GetStoreAvailabilityResponse").Add(NS, "GetStoreAvailabilityResult")
		res.Add(NS, "status").AddText(NS, "code", "0")
		res.AddText(NS, "storestatusid", strconv.Itoa(s.opts.StoreStatusID))
	case ActionPurchaseHistory:
		res := b.Add(NS, "GetPurchaseHistoryResponse").Add(NS, "GetPurchaseHistoryResult")
		res.Add(NS, "status").AddText(NS, "code", "0")
		res.Add(NS, "orderpurchases").AddText(NS, "count", "0")
	default:
		s.rt.Log.Debug("commerce unhandled action", "ip", web.ClientIP(r), "action", action[0])
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	out := soapxml.Marshal(env)
	s.rt.Log.Debug("commerce request", "ip", web.ClientIP(r), "action", action[0])
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.Write(out)
}
