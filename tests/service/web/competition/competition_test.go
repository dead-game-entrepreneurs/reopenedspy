package competition_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/competition"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gscert"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/service/web/webtest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const head = `<?xml version='1.0' encoding='utf8'?>` + "\n" + `<SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" ` +
	`xmlns:ns1="http://gamespy.net/competition/"><SOAP-ENV:Body>`
const tail = `</SOAP-ENV:Body></SOAP-ENV:Envelope>`

// certificate returns a signed certificate in the competition namespace.
func certificate(t *testing.T, profileID uint32, tamper bool) string {
	signing, peer := webtest.Keys(t)
	pk := gscert.NewPeerKey(peer)
	c := gscert.Certificate{Version: 1, NamespaceID: 1, UserID: 21, ProfileID: profileID, Expire: 1893456000,
		ProfileNick: "synthnick", UniqueNick: "Synth", CDKeyHash: "D41D8CD98F00B204E9800998ECF8427E", ServerData: make([]byte, 128)}
	c.PeerModulus, _ = hex.DecodeString(pk.Modulus)
	c.PeerExponent, _ = hex.DecodeString(pk.Exponent)
	rand.Read(c.ServerData)
	require.NoError(t, c.Sign(signing))
	pid := strconv.Itoa(int(profileID))
	if tamper {
		pid = strconv.Itoa(int(profileID) + 1)
	}
	return `<ns1:certificate><ns1:length>0</ns1:length><ns1:version>1</ns1:version><ns1:partnercode>0</ns1:partnercode>` +
		`<ns1:namespaceid>1</ns1:namespaceid><ns1:userid>21</ns1:userid><ns1:profileid>` + pid + `</ns1:profileid>` +
		`<ns1:expiretime>1893456000</ns1:expiretime><ns1:profilenick>synthnick</ns1:profilenick><ns1:uniquenick>Synth</ns1:uniquenick>` +
		`<ns1:cdkeyhash>D41D8CD98F00B204E9800998ECF8427E</ns1:cdkeyhash><ns1:peerkeymodulus>` + pk.Modulus + `</ns1:peerkeymodulus>` +
		`<ns1:peerkeyexponent>` + pk.Exponent + `</ns1:peerkeyexponent><ns1:serverdata>` + hex.EncodeToString(c.ServerData) +
		`</ns1:serverdata><ns1:signature>` + strings.ToUpper(hex.EncodeToString(c.Signature)) + `</ns1:signature></ns1:certificate>`
}

func envelope(inner string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`xmlns:ns1="http://gamespy.net/competition/"><SOAP-ENV:Body>` + inner + `</SOAP-ENV:Body></SOAP-ENV:Envelope>`
}

func serve(t *testing.T) (string, storage.Sake) {
	signing, _ := webtest.Keys(t)
	store := storage.NewMemory()
	svc := competition.New(servicetest.Runtime(t, "web", nil), competition.Deps{Store: store}, competition.Options{CertificateKey: &signing.PublicKey})
	return webtest.Serve(t, svc), store
}

var sessionPattern = regexp.MustCompile(`^` + regexp.QuoteMeta(head+`<ns1:CreateSessionResponse><ns1:CreateSessionResult><ns1:result>0</ns1:result><ns1:csid>`) +
	`([0-9a-f]{24})` + regexp.QuoteMeta(`</ns1:csid><ns1:ccid>`) + `([0-9a-f]{24})` +
	regexp.QuoteMeta(`</ns1:ccid></ns1:CreateSessionResult></ns1:CreateSessionResponse>`+tail) + `$`)

func createSession(t *testing.T, url string) (csid, ccid string) {
	res := webtest.SOAP(t, url, competition.NS+"CreateSession", envelope(`<ns1:CreateSession>`+certificate(t, 11, false)+
		`<ns1:profileid>11</ns1:profileid><ns1:gameid>1000</ns1:gameid></ns1:CreateSession>`))
	require.Equal(t, http.StatusOK, res.Status)
	m := sessionPattern.FindStringSubmatch(res.Body)
	require.NotNil(t, m, res.Body)
	return m[1], m[2]
}

func TestSessionsAndIntentions(t *testing.T) {
	url, store := serve(t)
	csid, ccid := createSession(t, url)
	sess, err := store.CompetitionSession(context.Background(), csid)
	require.NoError(t, err)
	require.EqualValues(t, 11, sess.ProfileID)
	require.False(t, sess.Matchless)

	intent := envelope(`<ns1:SetReportIntention>` + certificate(t, 11, false) + `<ns1:csid>` + csid + `</ns1:csid><ns1:ccid></ns1:ccid>` +
		`<ns1:authoritative>1</ns1:authoritative><ns1:gameid>1000</ns1:gameid></ns1:SetReportIntention>`)
	res := webtest.SOAP(t, url, competition.NS+"SetReportIntention", intent)
	require.Equal(t, head+`<ns1:SetReportIntentionResponse><ns1:SetReportIntentionResult><ns1:result>0</ns1:result><ns1:ccid>`+ccid+
		`</ns1:ccid></ns1:SetReportIntentionResult></ns1:SetReportIntentionResponse>`+tail, res.Body)

	res = webtest.SOAP(t, url, competition.NS+"CreateMatchlessSession", envelope(`<ns1:CreateMatchlessSession>`+certificate(t, 12, false)+
		`<ns1:gameid>1000</ns1:gameid><ns1:platformid>2</ns1:platformid></ns1:CreateMatchlessSession>`))
	require.Contains(t, res.Body, `<ns1:CreateMatchlessResponse><ns1:CreateMatchlessResult><ns1:result>0</ns1:result><ns1:csid>`)

	res = webtest.SOAP(t, url, competition.NS+"CreateSession", envelope(`<ns1:CreateSession>`+certificate(t, 11, true)+
		`<ns1:gameid>1000</ns1:gameid></ns1:CreateSession>`))
	require.Equal(t, head+`<ns1:CreateSessionResponse><ns1:CreateSessionResult><ns1:result>8</ns1:result></ns1:CreateSessionResult>`+
		`</ns1:CreateSessionResponse>`+tail, res.Body)
	res = webtest.SOAP(t, url, competition.NS+"CreateSession", envelope(`<ns1:CreateSession><ns1:gameid>1</ns1:gameid></ns1:CreateSession>`))
	require.Contains(t, res.Body, `<ns1:result>9</ns1:result>`)
	res = webtest.SOAP(t, url, competition.NS+"Unknown", envelope(``))
	require.Equal(t, http.StatusBadRequest, res.Status)
}

// report builds an ATLAS report: one player, one team, two game keys.
func report() []byte {
	var b bytes.Buffer
	w := func(v any) { binary.Write(&b, binary.BigEndian, v) }
	w(uint32(2))
	w(uint32(1))
	b.Write(make([]byte, 16))
	w(uint32(0))
	w(uint32(0))
	for _, v := range []uint16{1, 1, 2, 1, 1, 0} {
		w(v)
	}
	for range 6 {
		w(uint32(0))
	}
	b.Write(bytes.Repeat([]byte{0xab}, 16))
	w(uint32(1))
	b.Write(bytes.Repeat([]byte{0xcd}, 16))
	w(uint32(3)) // player result
	w(uint32(4)) // team result
	w(uint16(1))
	w(uint16(0))
	w(uint32(7))
	w(uint16(2))
	w(uint16(3))
	b.WriteByte(3)
	b.WriteString("map")
	w(uint16(1)) // player 0: one key
	w(uint16(5))
	w(uint16(2))
	b.WriteByte(9)
	w(uint16(1)) // team 0: one key
	w(uint16(6))
	w(uint16(4))
	binary.Write(&b, binary.LittleEndian, math.Float32bits(1.5))
	return b.Bytes()
}

// dime frames records; upstream pads 1-4 bytes the way OpenSpy read them.
func dime(upstream bool, records ...[]byte) []byte {
	var b bytes.Buffer
	pad := func(n, offset int) {
		if upstream {
			b.Write(make([]byte, 4-offset%4))
		} else {
			b.Write(make([]byte, (4-n%4)%4))
		}
	}
	for i, data := range records {
		id, typ := "id"+strconv.Itoa(i), "application/octet-stream"
		b.WriteByte(0x08)
		b.WriteByte(0x10)
		binary.Write(&b, binary.BigEndian, uint16(0))
		binary.Write(&b, binary.BigEndian, uint16(len(id)))
		binary.Write(&b, binary.BigEndian, uint16(len(typ)))
		binary.Write(&b, binary.BigEndian, uint32(len(data)))
		offset := 12
		b.WriteString(id)
		offset += len(id)
		pad(len(id), offset)
		offset += 4 - offset%4
		b.WriteString(typ)
		offset += len(typ)
		pad(len(typ), offset)
		offset += 4 - offset%4
		b.Write(data)
		offset += len(data)
		pad(len(data), offset)
	}
	return b.Bytes()
}

func TestSubmitReport(t *testing.T) {
	for _, upstream := range []bool{false, true} {
		t.Run(strconv.FormatBool(upstream), func(t *testing.T) {
			url, store := serve(t)
			csid, ccid := createSession(t, url)
			soap := envelope(`<ns1:SubmitReport>` + certificate(t, 11, false) + `<ns1:csid>` + csid + `</ns1:csid><ns1:ccid>` + ccid +
				`</ns1:ccid><ns1:authoritative>1</ns1:authoritative><ns1:gameid>1000</ns1:gameid></ns1:SubmitReport>`)
			res := webtest.SOAP(t, url, competition.NS+"SubmitReport", string(dime(upstream, []byte(soap), report())))
			require.Equal(t, head+`<ns1:SubmitReportResponse><ns1:SubmitReportResult><ns1:result>0</ns1:result></ns1:SubmitReportResult>`+
				`</ns1:SubmitReportResponse>`+tail, res.Body)
			reps, err := store.CompetitionReports(context.Background(), csid)
			require.NoError(t, err)
			require.Len(t, reps, 1)
			var got map[string]any
			require.NoError(t, json.Unmarshal(reps[0].Report, &got))
			require.Equal(t, map[string]any{"1": 7.0, "2": "map"}, got["game_keys"])
			require.Equal(t, []any{map[string]any{"5": 9.0}}, got["player_keys"])
			require.Equal(t, []any{map[string]any{"6": 1.5}}, got["team_keys"])
			require.Equal(t, []any{map[string]any{"connection_id": strings.Repeat("ab", 16), "team": 1.0}}, got["roster"])
			require.Equal(t, map[string]any{"player_results": []any{map[string]any{"result": 3.0}}, "team_results": []any{map[string]any{"result": 4.0}}}, got["result_section"])

			other := strings.Replace(soap, csid, "0123456789abcdef01234567", 1)
			res = webtest.SOAP(t, url, competition.NS+"SubmitReport", string(dime(upstream, []byte(other), report())))
			require.Contains(t, res.Body, `<ns1:result>7</ns1:result>`)
			res = webtest.SOAP(t, url, competition.NS+"SubmitReport", string(dime(upstream, []byte(soap), []byte{1, 2})))
			require.Equal(t, http.StatusInternalServerError, res.Status)
		})
	}
}

func TestCheckProfileOnBanList(t *testing.T) {
	url, _ := serve(t)
	res := webtest.SOAP(t, url, competition.NS+"CheckProfileOnBanList", envelope(`<ns1:CheckProfileOnBanList><ns1:HostProfileId>11</ns1:HostProfileId>`+
		`<ns1:HostPlatformId>1</ns1:HostPlatformId></ns1:CheckProfileOnBanList>`))
	require.Equal(t, head+`<ns1:CheckProfileOnBanListResponse><ns1:CheckProfileOnBanListResult><ns1:result>0</ns1:result><ns1:UserConfig>`+
		`<ns1:ProfileID>11</ns1:ProfileID><ns1:PlatformID>1</ns1:PlatformID><ns1:IsBanned>false</ns1:IsBanned></ns1:UserConfig>`+
		`</ns1:CheckProfileOnBanListResult></ns1:CheckProfileOnBanListResponse>`+tail, res.Body)
	res = webtest.SOAP(t, url, competition.NS+"CheckProfileOnBanList", envelope(`<ns1:CheckProfileOnBanList><ns1:HostProfileId>11</ns1:HostProfileId></ns1:CheckProfileOnBanList>`))
	require.Equal(t, http.StatusInternalServerError, res.Status)
}
