package auth_test

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/hex"
	"math/big"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/auth"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gscert"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/soapxml"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/service/web/webtest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

var expires = time.Unix(1893456000, 0)

var synth = auth.Login{ProfileID: 11, UserID: 21, PartnerCode: 0, NamespaceID: 1, Nick: "synthnick", UniqueNick: "Synth", ExpiresAt: expires}

type accounts struct{ issued []int64 }

func (a *accounts) LoginNick(ctx context.Context, nick, email string, ns, pc int, password string) (auth.Login, error) {
	if nick != synth.Nick || email != "synth-mail" {
		return auth.Login{}, auth.ErrNoSuchUser
	}
	if password != "secret1" {
		return auth.Login{}, auth.ErrBadPassword
	}
	return synth, nil
}

func (a *accounts) LoginUniqueNick(ctx context.Context, nick string, ns, pc int, password string) (auth.Login, error) {
	if nick != synth.UniqueNick || pc != 0 {
		return auth.Login{}, auth.ErrNoSuchUser
	}
	if password != "secret1" {
		return auth.Login{}, auth.ErrBadPassword
	}
	return synth, nil
}

func (a *accounts) LoginAuthToken(ctx context.Context, token, challenge string) (auth.Login, error) {
	if token == "tok" && challenge == "chal" {
		return synth, nil
	}
	return auth.Login{}, auth.ErrBadPassword
}

func (a *accounts) IssueAuthToken(ctx context.Context, pid int64, exp time.Duration) (string, string, error) {
	a.issued = append(a.issued, pid)
	return "token-" + strconv.FormatInt(pid, 10), "challenge-" + exp.String(), nil
}

func serve(t *testing.T, ps3 int64) (string, *accounts) {
	signing, peer := webtest.Keys(t)
	acc := &accounts{}
	svc := auth.New(servicetest.Runtime(t, "web", nil), auth.Deps{Accounts: acc}, auth.Options{SigningKey: signing, PeerKey: peer, PS3ProfileID: ps3})
	return webtest.Serve(t, svc), acc
}

func password(t *testing.T, plain string) string {
	signing, _ := webtest.Keys(t)
	enc, err := rsa.EncryptPKCS1v15(rand.Reader, &signing.PublicKey, []byte(plain))
	require.NoError(t, err)
	return hex.EncodeToString(enc)
}

func envelope(inner string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`xmlns:ns1="http://gamespy.net/AuthService/"><SOAP-ENV:Body>` + inner + `</SOAP-ENV:Body></SOAP-ENV:Envelope>`
}

func uniqueNickRequest(t *testing.T, nick, pw string, partner int) string {
	return envelope(`<ns1:LoginUniqueNick><ns1:version>1</ns1:version><ns1:partnercode>` + strconv.Itoa(partner) +
		`</ns1:partnercode><ns1:namespaceid>1</ns1:namespaceid><ns1:uniquenick>` + nick +
		`</ns1:uniquenick><ns1:password><ns1:Value>` + password(t, pw) + `</ns1:Value></ns1:password></ns1:LoginUniqueNick>`)
}

const head = `<?xml version='1.0' encoding='utf8'?>` + "\n" + `<SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" ` +
	`xmlns:ns1="http://gamespy.net/AuthService/"><SOAP-ENV:Body>`

func failure(result string, code int) string {
	return head + "<ns1:" + result + "><ns1:responseCode>" + strconv.Itoa(code) + "</ns1:responseCode></ns1:" + result +
		"></SOAP-ENV:Body></SOAP-ENV:Envelope>"
}

func TestLoginUniqueNickCertificate(t *testing.T) {
	url, _ := serve(t, 0)
	signing, peer := webtest.Keys(t)
	res := webtest.SOAP(t, url, auth.NS+"LoginUniqueNick", uniqueNickRequest(t, "Synth", "secret1", 0))
	require.Equal(t, http.StatusOK, res.Status)
	require.Equal(t, "application/xml", res.Header.Get("Content-Type"))

	pk := gscert.NewPeerKey(peer)
	want := regexp.QuoteMeta(head+`<ns1:LoginUniqueNickResult><ns1:responseCode>0</ns1:responseCode><ns1:peerkeyprivate>`+pk.Private+
		`</ns1:peerkeyprivate><ns1:certificate><ns1:length>0</ns1:length><ns1:version>1</ns1:version><ns1:partnercode>0</ns1:partnercode>`+
		`<ns1:namespaceid>1</ns1:namespaceid><ns1:userid>21</ns1:userid><ns1:profileid>11</ns1:profileid><ns1:expiretime>1893456000</ns1:expiretime>`+
		`<ns1:profilenick>synthnick</ns1:profilenick><ns1:uniquenick>Synth</ns1:uniquenick><ns1:cdkeyhash>D41D8CD98F00B204E9800998ECF8427E</ns1:cdkeyhash>`+
		`<ns1:peerkeymodulus>`+pk.Modulus+`</ns1:peerkeymodulus><ns1:peerkeyexponent>010001</ns1:peerkeyexponent><ns1:serverdata>`) +
		`([0-9a-f]{256})` + regexp.QuoteMeta(`</ns1:serverdata><ns1:signature>`) + `([0-9A-F]{256})` +
		regexp.QuoteMeta(`</ns1:signature></ns1:certificate></ns1:LoginUniqueNickResult></SOAP-ENV:Body></SOAP-ENV:Envelope>`)
	m := regexp.MustCompile("^" + want + "$").FindStringSubmatch(res.Body)
	require.NotNil(t, m, res.Body)

	modulus, _ := hex.DecodeString(pk.Modulus)
	server, _ := hex.DecodeString(m[1])
	sig, _ := hex.DecodeString(m[2])
	cert := gscert.Certificate{Version: 1, NamespaceID: 1, UserID: 21, ProfileID: 11, Expire: 1893456000,
		ProfileNick: "synthnick", UniqueNick: "Synth", CDKeyHash: "D41D8CD98F00B204E9800998ECF8427E",
		PeerModulus: modulus, PeerExponent: []byte{1, 0, 1}, ServerData: server, Signature: sig}
	require.True(t, cert.Verify(&signing.PublicKey))
	cert.ProfileID = 12
	require.False(t, cert.Verify(&signing.PublicKey))

	d, ok := new(big.Int).SetString(pk.Private, 16)
	require.True(t, ok)
	require.Zero(t, d.Cmp(peer.D))
}

func TestLoginFailures(t *testing.T) {
	url, _ := serve(t, 0)
	res := webtest.SOAP(t, url, auth.NS+"LoginUniqueNick", uniqueNickRequest(t, "Synth", "wrong", 0))
	require.Equal(t, failure("LoginUniqueNickResult", auth.CodeInvalidPassword), res.Body)
	res = webtest.SOAP(t, url, auth.NS+"LoginUniqueNick", uniqueNickRequest(t, "Nobody", "secret1", 0))
	require.Equal(t, failure("LoginUniqueNickResult", auth.CodeUserNotFound), res.Body)
	// A product ID sent as partner code (above 1000) logs in as partner 0.
	res = webtest.SOAP(t, url, auth.NS+"LoginUniqueNick", uniqueNickRequest(t, "Synth", "secret1", 11067))
	require.Contains(t, res.Body, "<ns1:responseCode>0</ns1:responseCode>")

	res = webtest.SOAP(t, url, auth.NS+"LoginUniqueNick", "not xml")
	require.Equal(t, failure("LoginUniqueNickResult", auth.CodeServerError), res.Body)
	bad := strings.Replace(uniqueNickRequest(t, "Synth", "secret1", 0), "<ns1:Value>", "<ns1:Value>zz", 1)
	res = webtest.SOAP(t, url, auth.NS+"LoginUniqueNick", bad)
	require.Equal(t, failure("LoginUniqueNickResult", auth.CodeServerError), res.Body)

	res = webtest.SOAP(t, url, auth.NS+"LoginNothing", uniqueNickRequest(t, "Synth", "secret1", 0))
	require.Equal(t, http.StatusBadRequest, res.Status)
	res = webtest.Do(t, http.MethodPost, url, "x")
	require.Equal(t, http.StatusBadRequest, res.Status)
	res = webtest.Do(t, http.MethodGet, url, "")
	require.Equal(t, http.StatusNotFound, res.Status)
}

func TestLoginProfileAndRemoteAuth(t *testing.T) {
	url, _ := serve(t, 0)
	body := envelope(`<ns1:LoginProfile><ns1:partnercode>0</ns1:partnercode><ns1:namespaceid>1</ns1:namespaceid>` +
		`<ns1:email>synth-mail</ns1:email><ns1:profilenick>synthnick</ns1:profilenick><ns1:password><ns1:Value>` +
		password(t, "secret1") + `</ns1:Value></ns1:password></ns1:LoginProfile>`)
	res := webtest.SOAP(t, url, auth.NS+"LoginProfile", body)
	require.True(t, strings.HasPrefix(res.Body, head+"<ns1:LoginProfileResult><ns1:responseCode>0</ns1:responseCode><ns1:peerkeyprivate>"), res.Body)

	// The PS3 client uses an "s1" prefix for the declared ns1 namespace.
	remote := envelope(`<s1:LoginRemoteAuth><s1:authtoken>tok</s1:authtoken><s1:challenge>chal</s1:challenge></s1:LoginRemoteAuth>`)
	res = webtest.SOAP(t, url, auth.NS+"LoginRemoteAuth", remote)
	require.Contains(t, res.Body, "<ns1:LoginRemoteAuthResult><ns1:responseCode>0</ns1:responseCode>")
	remote = strings.Replace(remote, ">chal<", ">nope<", 1)
	res = webtest.SOAP(t, url, auth.NS+"LoginRemoteAuth", remote)
	require.Equal(t, failure("LoginRemoteAuthResult", auth.CodeInvalidPassword), res.Body)
}

func TestLoginPs3Cert(t *testing.T) {
	req := envelope(`<ns1:LoginPs3Cert><ns1:gameid>1</ns1:gameid><ns1:partnercode>0</ns1:partnercode><ns1:namespaceid>1</ns1:namespaceid>` +
		`<ns1:npticket><ns1:Value>00</ns1:Value></ns1:npticket></ns1:LoginPs3Cert>`)
	url, _ := serve(t, 0)
	res := webtest.SOAP(t, url, auth.NS+"LoginPs3Cert", req)
	require.Equal(t, failure("LoginPs3CertResult", auth.CodeUserNotFound), res.Body)

	url, acc := serve(t, 55697)
	res = webtest.SOAP(t, url, auth.NS+"LoginPs3Cert", req)
	require.Equal(t, head+`<ns1:LoginPs3CertResult><ns1:responseCode>0</ns1:responseCode><ns1:authToken>token-55697</ns1:authToken>`+
		`<ns1:partnerChallenge>challenge-1h0m0s</ns1:partnerChallenge></ns1:LoginPs3CertResult></SOAP-ENV:Body></SOAP-ENV:Envelope>`, res.Body)
	require.Equal(t, []int64{55697}, acc.issued)
}

func TestMarshalMatchesElementTree(t *testing.T) {
	env, body := soapxml.NewEnvelope()
	r := body.Add("http://gamespy.net/sake", "CreateRecordResponse")
	r.AddText("http://gamespy.net/sake", "CreateRecordResult", "a<b&c>")
	r.AddText("http://gamespy.net/sake", "empty", "")
	r.Add("http://gamespy.net/other", "x")
	require.Equal(t, `<?xml version='1.0' encoding='utf8'?>`+"\n"+
		`<SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" xmlns:ns1="http://gamespy.net/sake" xmlns:ns2="http://gamespy.net/other">`+
		`<SOAP-ENV:Body><ns1:CreateRecordResponse><ns1:CreateRecordResult>a&lt;b&amp;c&gt;</ns1:CreateRecordResult><ns1:empty /><ns2:x /></ns1:CreateRecordResponse>`+
		`</SOAP-ENV:Body></SOAP-ENV:Envelope>`, string(soapxml.Marshal(env)))
}
