package gsa_test

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"image"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/gsa"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/service/web/webtest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

type passwords map[int64]string

func (p passwords) CheckProfilePassword(ctx context.Context, pid int64, pw string) (bool, error) {
	want, ok := p[pid]
	return ok && pw == want, nil
}

type clubs struct{ saved []gsa.ChatClub }

func (c *clubs) SaveChatClub(ctx context.Context, club gsa.ChatClub) error {
	c.saved = append(c.saved, club)
	return nil
}

type fixture struct {
	url   string
	store *storage.Memory
	clubs *clubs
}

func serve(t *testing.T, static string) fixture {
	store := storage.NewMemory()
	cl := &clubs{}
	svc := gsa.New(servicetest.Runtime(t, "web", nil), gsa.Deps{Store: store, Passwords: passwords{11: "secret1"}, ChatClubs: cl},
		gsa.Options{StaticDir: static, CatalogTTL: time.Nanosecond})
	return fixture{url: webtest.Serve(t, svc), store: store, clubs: cl}
}

func get(t *testing.T, f fixture, path string) webtest.Response {
	return webtest.Do(t, http.MethodGet, f.url+path, "")
}

func TestMOTD(t *testing.T) {
	f := serve(t, "")
	require.Equal(t, `\newver\0`, get(t, f, "/motd/vercheck.asp").Body)
	require.Equal(t, `\newver\0`, get(t, f, "/MOTD/VerCheck.aspx").Body, "Express routes ignore case")
	require.Equal(t, `\isreg\1\cookie\361\`, get(t, f, "/motd/validate.asp?cookie=100").Body)
	require.Equal(t, `\isreg\1\cookie\685\`, get(t, f, "/motd/validate.asp?cookie=110").Body)
	require.Equal(t, `\isreg\1\cookie\NaN\`, get(t, f, "/motd/validate.asp").Body)
	require.Equal(t, "", get(t, f, "/motd/motd.asp").Body)
	require.Equal(t, "GSA EULA", get(t, f, "/software/eula/").Body)
	require.Contains(t, get(t, f, "/users/features.asmx/GetFeatures").Body, "<FeatureID>10013</FeatureID>")
	require.Equal(t, http.StatusNotFound, get(t, f, "/nothing").Status)
}

func TestSoftwareServices(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "services", "synthgame", "8287"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "services", "synthgame", "8287", "service_tab.png"), []byte("png"), 0o644))
	f := serve(t, dir)
	t1 := time.Unix(1600000000, 0).UTC()
	t2 := time.Unix(1700000000, 0).UTC()
	require.NoError(t, f.store.GSAReplaceCatalog(context.Background(), storage.GSACatalog{
		Services: []storage.GSAService{
			{ID: 1, Name: "synthgame", Keys: "fullname=Synthetic\n", Modified: t1, Active: true},
			{ID: 2, Name: "hidden", Keys: "fullname=Hidden\n", Modified: t2, Active: true},
		},
		Files: []storage.GSAFile{
			{ID: 1, ServiceID: 1, Name: "service_tab.png", FSVID: 8287, Num1: 0, Num2: 2, Modified: t1},
			{ID: 2, ServiceID: 1, Name: "missing.psd", FSVID: 8287, Num1: 1, Num2: 3, Modified: t2},
		},
		Detections: []storage.GSADetection{{ID: 1, ServiceID: 1, Keys: "findexename=synth.exe\n", Modified: t1}},
		Visible:    []storage.GSAVisibility{{ServiceID: 1, ProductID: 60}},
	}))
	sum := md5.Sum([]byte("png"))
	empty := md5.Sum(nil)
	q := url.Values{"mode": {"files"}, "services": {`SynthGame\nothing`}, "since": {"0"}}
	require.Equal(t, "[synthgame]\nfmt=1600000000\nfsvid=8287\nservice_tab.png=0\\2\\"+hex.EncodeToString(sum[:])+
		"\nmissing.psd=1\\3\\"+hex.EncodeToString(empty[:])+"\n", get(t, f, "/software/services/index.aspx?"+q.Encode()).Body)
	q.Set("since", "1650000000")
	require.Equal(t, "", get(t, f, "/software/services/index.aspx?"+q.Encode()).Body)
	require.Equal(t, "[synthgame]\nfpmt=1600000000\nfullname=Synthetic\n[hidden]\nfpmt=1700000000\nfullname=Hidden\n",
		get(t, f, "/software/services/index.aspx?mode=full").Body)
	require.Equal(t, "synthgame - 1600000000 1600000000 1700000000\n", get(t, f, "/software/services/index.aspx?mode=modified&since=1650000000").Body)
	require.Equal(t, "", get(t, f, "/software/services/index.aspx?mode=modified").Body, "a missing since prints nothing upstream")
	require.Equal(t, "[synthgame]\ndmt=1600000000\nfindexename=synth.exe\n", get(t, f, "/software/services/index.aspx?mode=detect&since=1").Body)
	require.Equal(t, "png", get(t, f, "/software/services/synthgame/8287/service_tab.png").Body, "static files")
}

func pngImage(w, h int) []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

func postPicture(t *testing.T, f fixture, path string, data []byte) string {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	w, _ := mw.CreateFormFile("file", "pic.png")
	w.Write(data)
	mw.Close()
	return webtest.Do(t, http.MethodPost, f.url+path, b.String(), "Content-Type: "+mw.FormDataContentType()).Body
}

func TestPortraitsAndFiles(t *testing.T) {
	f := serve(t, "")
	require.Equal(t, "GSIERR: Credentials invalid", postPicture(t, f, "/software/imglib/ppost.asp?pid=11&picnum=1&ppass=wrong", pngImage(96, 96)))
	require.Equal(t, "GSIERR: image size must be exactly 96x96", postPicture(t, f, "/software/imglib/ppost.asp?pid=11&picnum=1&ppass=secret1", pngImage(20, 16)))
	require.Equal(t, "GSIOK", postPicture(t, f, "/software/imglib/ppost.asp?pid=11&picnum=1&ppass=secret1", pngImage(96, 96)))
	require.Equal(t, "GSIOK", postPicture(t, f, "/software/imglib/ippost.asp?pid=11&picnum=12&ppass=secret1", pngImage(20, 16)))
	res := get(t, f, "/software/imglib/portraits/user/0/0/11/01001.jpg")
	require.Equal(t, http.StatusOK, res.Status)
	require.Equal(t, string(pngImage(96, 96)), res.Body)
	require.Equal(t, http.StatusOK, get(t, f, "/software/imglib/icons/user/0/0/11/01002.bmp").Status)
	require.Equal(t, http.StatusNotFound, get(t, f, "/software/imglib/portraits/user/0/0/11/01002.jpg").Status)
	require.Equal(t, http.StatusNotFound, get(t, f, "/software/imglib/portraits/user/0/0/11/01001").Status)

	res = webtest.Do(t, http.MethodPost, f.url+"/software/imglib/userfilepost.asp?pid=1234567&fname=notes.txt", "data=hi%C3%A9", "Content-Type: application/x-www-form-urlencoded")
	require.Equal(t, "GSIOK", res.Body)
	res = get(t, f, "/software/imglib/userfiles/1/234/567/notes.txt")
	require.Equal(t, "hi\xe9", res.Body, "stored as latin1 bytes like Buffer.from(s, 'ascii')")
}

func TestChatClubs(t *testing.T) {
	f := serve(t, "")
	res := get(t, f, "/software/chatclubs/club.aspx?cmd=create&pid=11&title=My%20Club&privpw=pw")
	require.Regexp(t, `^OK_CREATE\\#gsp!cc_11_[a-z0-9]{7}\\My Club\\pw$`, res.Body)
	require.Len(t, f.clubs.saved, 1)
	require.Equal(t, int64(11), f.clubs.saved[0].OwnerProfileID)
	require.Equal(t, "pw", f.clubs.saved[0].Password)
	chanName := f.clubs.saved[0].Channel
	res = get(t, f, "/software/chatclubs/club.aspx?cmd=modify&pid=11&chan="+url.QueryEscape(chanName)+"&title=New")
	require.Equal(t, `OK_MODIFY\`+chanName+`\New`, res.Body)
	res = get(t, f, "/software/chatclubs/club.aspx?cmd=modify&pid=11&chan=%23gsp!synthgame&title=Hijack")
	require.Equal(t, `ERR_FAILURE\Internal error`, res.Body)
	require.Equal(t, `OK_GETPW\`, get(t, f, "/software/chatclubs/club.aspx?cmd=getpw&chan=x").Body)
	require.Equal(t, `ERR_CLUBLIMIT\You have reached the maximum limit of 5 userrooms`, get(t, f, "/software/chatclubs/club.aspx").Body)
}
