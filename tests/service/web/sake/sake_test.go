package sake_test

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/web/sake"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/storage"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/service/web/webtest"
	"github.com/dead-game-entrepreneurs/reopenedspy/tests/support/servicetest"
)

const action = "http://gamespy.net/sake/"

func head(ns string) string {
	return `<?xml version='1.0' encoding='utf8'?>` + "\n" + `<SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`xmlns:ns1="` + ns + `"><SOAP-ENV:Body>`
}

const tail = `</SOAP-ENV:Body></SOAP-ENV:Envelope>`

func envelope(name, ticket, inner string) string {
	return `<?xml version="1.0" encoding="UTF-8"?><SOAP-ENV:Envelope xmlns:SOAP-ENV="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`xmlns:ns1="http://gamespy.net/sake"><SOAP-ENV:Body><ns1:` + name + `><ns1:gameid>1000</ns1:gameid><ns1:secretKey>x</ns1:secretKey>` +
		`<ns1:loginTicket>` + ticket + `</ns1:loginTicket>` + inner + `</ns1:` + name + `></SOAP-ENV:Body></SOAP-ENV:Envelope>`
}

func value(name, typ, v string) string {
	return `<ns1:RecordField><ns1:name>` + name + `</ns1:name><ns1:value><ns1:` + typ + `><ns1:value>` + v +
		`</ns1:value></ns1:` + typ + `></ns1:value></ns1:RecordField>`
}

func fields(names ...string) string {
	var b strings.Builder
	b.WriteString("<ns1:fields>")
	for _, n := range names {
		b.WriteString("<ns1:string>" + n + "</ns1:string>")
	}
	b.WriteString("</ns1:fields>")
	return b.String()
}

type fixture struct {
	url   string
	store *storage.Memory
}

func serve(t *testing.T, opts sake.Options) fixture {
	store := storage.NewMemory()
	sessions := webtest.Sessions{"ticket11": {11, 21}, "ticket12": {12, 22}}
	svc := sake.New(servicetest.Runtime(t, "web", nil), sake.Deps{Sessions: sessions, Store: store}, opts)
	return fixture{url: webtest.Serve(t, svc), store: store}
}

func (f fixture) call(t *testing.T, name, ticket, inner string) string {
	res := webtest.SOAP(t, f.url, action+name, envelope(name, ticket, inner))
	require.Equal(t, http.StatusOK, res.Status, res.Body)
	return res.Body
}

func (f fixture) create(t *testing.T, ticket, values string) string {
	return f.call(t, "CreateRecord", ticket, `<ns1:tableid>scores</ns1:tableid><ns1:values>`+values+`</ns1:values>`)
}

func TestCreateAndGetMyRecords(t *testing.T) {
	f := serve(t, sake.Options{})
	body := f.create(t, "ticket11", value("score", "intValue", "10")+value("name", "asciiStringValue", "Synth")+
		value("ratio", "floatValue", "100")+value("ok", "booleanValue", "true")+value("when", "dateAndTimeValue", "2020-01-02T03:04:05Z")+
		value("blank", "unicodeStringValue", ""))
	require.Equal(t, head("http://gamespy.net/sake")+`<ns1:CreateRecordResponse><ns1:CreateRecordResult>Success</ns1:CreateRecordResult>`+
		`<ns1:recordid>1</ns1:recordid></ns1:CreateRecordResponse>`+tail, body)

	body = f.call(t, "GetMyRecords", "ticket11", `<ns1:tableid>scores</ns1:tableid>`+fields("recordid", "ownerid", "score", "missing", "name", "ratio", "ok", "when", "blank", "row"))
	rv := func(name, typ, v string) string {
		if v == "" {
			return `<ns1:RecordValue><ns1:name>` + name + `</ns1:name><ns1:` + typ + `><ns1:value /></ns1:` + typ + `></ns1:RecordValue>`
		}
		return `<ns1:RecordValue><ns1:name>` + name + `</ns1:name><ns1:` + typ + `><ns1:value>` + v + `</ns1:value></ns1:` + typ + `></ns1:RecordValue>`
	}
	require.Equal(t, head(action)+`<ns1:GetMyRecordsResponse><ns1:GetMyRecordsResult>Success</ns1:GetMyRecordsResult><ns1:values><ns1:ArrayOfRecordValue>`+
		rv("recordid", "intValue", "1")+rv("ownerid", "intValue", "11")+rv("score", "intValue", "10")+rv("name", "asciiStringValue", "Synth")+
		rv("ratio", "floatValue", "100.0")+rv("ok", "booleanValue", "true")+rv("when", "dateAndTimeValue", "2020-01-02T03:04:05Z")+
		rv("blank", "unicodeStringValue", "")+rv("row", "intValue", "1")+
		`</ns1:ArrayOfRecordValue></ns1:values></ns1:GetMyRecordsResponse>`+tail, body)

	body = f.call(t, "GetMyRecords", "ticket12", `<ns1:tableid>scores</ns1:tableid>`+fields("score"))
	require.Contains(t, body, `<ns1:GetMyRecordsResult>Success</ns1:GetMyRecordsResult><ns1:values /></ns1:GetMyRecordsResponse>`)
	body = f.call(t, "GetMyRecords", "ticket11", `<ns1:tableid>nothing</ns1:tableid>`+fields("score"))
	require.Equal(t, head(action)+`<ns1:GetMyRecordsResponse><ns1:GetMyRecordsResult>RecordNotFound</ns1:GetMyRecordsResult></ns1:GetMyRecordsResponse>`+tail, body)
	body = f.create(t, "bogus", value("score", "intValue", "1"))
	require.Equal(t, head("http://gamespy.net/sake")+`<ns1:CreateRecordResponse><ns1:CreateRecordResult>LoginTicketInvalid</ns1:CreateRecordResult></ns1:CreateRecordResponse>`+tail, body)

	res := webtest.SOAP(t, f.url, action+"CreateRecord", envelope("CreateRecord", "ticket11", `<ns1:tableid>scores</ns1:tableid>`))
	require.Equal(t, http.StatusInternalServerError, res.Status, "values are required")
	res = webtest.SOAP(t, f.url, action+"Nope", envelope("Nope", "ticket11", ""))
	require.Equal(t, http.StatusBadRequest, res.Status)
}

func TestUpdateDeleteRate(t *testing.T) {
	f := serve(t, sake.Options{})
	f.create(t, "ticket11", value("score", "intValue", "10")+value("name", "asciiStringValue", "a"))
	upd := `<ns1:tableid>scores</ns1:tableid><ns1:recordid>1</ns1:recordid><ns1:values>` + value("score", "intValue", "20") + `</ns1:values>`
	body := f.call(t, "UpdateRecord", "ticket12", upd)
	require.Contains(t, body, `<ns1:UpdateRecordResult>RecordNotFound</ns1:UpdateRecordResult>`)
	body = f.call(t, "UpdateRecord", "ticket11", upd)
	require.Equal(t, head(action)+`<ns1:UpdateRecordResponse><ns1:UpdateRecordResult>Success</ns1:UpdateRecordResult></ns1:UpdateRecordResponse>`+tail, body)
	recs, err := f.store.SakeRecords(context.Background(), storage.SakeRecordQuery{GameID: 1000, Table: "scores"})
	require.NoError(t, err)
	require.Equal(t, "20", recs[0].Fields["score"].Value)
	require.Equal(t, "a", recs[0].Fields["name"].Value)

	rate := `<ns1:tableid>scores</ns1:tableid><ns1:recordid>1</ns1:recordid><ns1:rating>3</ns1:rating>`
	body = f.call(t, "RateRecord", "ticket12", rate)
	require.Equal(t, head(action)+`<ns1:RateRecordResponse><ns1:RateRecordResult>Success</ns1:RateRecordResult><ns1:numRatings>1</ns1:numRatings>`+
		`<ns1:averageRating>3.0</ns1:averageRating></ns1:RateRecordResponse>`+tail, body)
	body = f.call(t, "GetSpecificRecords", "ticket12", `<ns1:tableid>scores</ns1:tableid><ns1:recordids><ns1:int>1</ns1:int></ns1:recordids>`+
		fields("num_ratings", "average_rating", "my_rating"))
	require.Contains(t, body, `<ns1:name>num_ratings</ns1:name><ns1:intValue><ns1:value>1</ns1:value></ns1:intValue>`)
	require.Contains(t, body, `<ns1:name>average_rating</ns1:name><ns1:floatValue><ns1:value>3.0</ns1:value></ns1:floatValue>`)
	require.Contains(t, body, `<ns1:name>my_rating</ns1:name><ns1:intValue><ns1:value>3</ns1:value></ns1:intValue>`)

	del := `<ns1:tableid>scores</ns1:tableid><ns1:recordid>1</ns1:recordid>`
	require.Contains(t, f.call(t, "DeleteRecord", "ticket12", del), `<ns1:DeleteRecordResult>RecordNotFound</ns1:DeleteRecordResult>`)
	require.Equal(t, head(action)+`<ns1:DeleteRecordResponse><ns1:DeleteRecordResult>Success</ns1:DeleteRecordResult></ns1:DeleteRecordResponse>`+tail,
		f.call(t, "DeleteRecord", "ticket11", del))

	require.Equal(t, head(action)+`<ns1:GetRecordLimitResponse><ns1:GetRecordLimitResult>Success</ns1:GetRecordLimitResult>`+
		`<ns1:limitPerOwner>5000</ns1:limitPerOwner><ns1:numOwned>1</ns1:numOwned></ns1:GetRecordLimitResponse>`+tail,
		f.call(t, "GetRecordLimit", "ticket11", `<ns1:tableid>scores</ns1:tableid>`))
}

func TestSearch(t *testing.T) {
	f := serve(t, sake.Options{})
	for _, r := range []struct{ ticket, score, name string }{{"ticket11", "5", "a"}, {"ticket12", "9", "b"}, {"ticket11", "7", "b"}, {"ticket12", "3", "c"}} {
		f.create(t, r.ticket, value("score", "intValue", r.score)+value("name", "asciiStringValue", r.name))
	}
	search := func(extra string) string {
		return f.call(t, "SearchForRecords", "ticket11", `<ns1:tableid>scores</ns1:tableid>`+fields("recordid")+extra)
	}
	ids := func(body string) []string {
		var out []string
		for _, part := range strings.Split(body, "<ns1:value>")[1:] {
			out = append(out, part[:strings.Index(part, "<")])
		}
		return out
	}
	require.Equal(t, []string{"1", "2", "3", "4"}, ids(search("")))
	require.Equal(t, []string{"2", "3"}, ids(search(`<ns1:filter>score &gt; 4 and name = 'b'</ns1:filter>`)))
	require.Equal(t, []string{"2", "3", "1", "4"}, ids(search(`<ns1:sort>score desc</ns1:sort>`)))
	require.Equal(t, []string{"3", "1"}, ids(search(`<ns1:sort>score desc</ns1:sort><ns1:offset>1</ns1:offset><ns1:max>2</ns1:max>`)))
	require.Equal(t, []string{"4", "1"}, ids(search(`<ns1:filter>score &lt; 6 OR name == "x"</ns1:filter>`+`<ns1:sort>name desc</ns1:sort>`)))
	require.Equal(t, []string{"1", "3"}, ids(search(`<ns1:filter>ownerid = 11</ns1:filter>`)))
	require.Equal(t, []string{"2", "4"}, ids(search(`<ns1:ownerids><ns1:int>12</ns1:int></ns1:ownerids>`)))
	require.Empty(t, ids(search(`<ns1:filter>score = '5'</ns1:filter>`)), "a string never equals a number")
	res := webtest.SOAP(t, f.url, action+"SearchForRecords", envelope("SearchForRecords", "ticket11", `<ns1:tableid>scores</ns1:tableid>`+fields("recordid")+
		`<ns1:filter>orders &gt; 5</ns1:filter>`))
	require.Equal(t, http.StatusInternalServerError, res.Status, `"or" at a token start is an operator upstream`)

	require.Contains(t, f.call(t, "GetRecordCount", "ticket11", `<ns1:tableid>scores</ns1:tableid><ns1:filter>score &gt;= 5</ns1:filter>`),
		`<ns1:GetRecordCountResult>Success</ns1:GetRecordCountResult><ns1:count>3</ns1:count>`)
	body := f.call(t, "GetRandomRecord", "ticket11", `<ns1:tableid>scores</ns1:tableid>`+fields("recordid"))
	require.Len(t, ids(body), 1)
	require.Equal(t, head(action)+`<ns1:GetRandomRecordsResponse><ns1:GetRandomRecordsResult>Success</ns1:GetRandomRecordsResult><ns1:values />`+
		`</ns1:GetRandomRecordsResponse>`+tail, f.call(t, "GetRandomRecords", "ticket11", ``))
}

func TestFilterParser(t *testing.T) {
	for _, bad := range []string{"orders > 5", "score", "5 = score", "a = 1 and b"} {
		_, err := sake.ParseFilter(bad)
		require.Error(t, err, bad)
	}
	for _, good := range []string{"score = 1", "score>=1&&name='x y'", "a = 1 or b = 2 and c = 3", "score = -5", "(score = 1)"} {
		_, err := sake.ParseFilter(good)
		require.NoError(t, err, good)
	}
	require.Equal(t, []sake.SortKey{{Path: "data.score.value", Desc: true}, {Path: "recordid"}}, sake.ParseSort("score desc, recordid"))
	require.Equal(t, "1e+16", sake.PyFloat(1e16))
	require.Equal(t, "1234567.5", sake.PyFloat(1234567.5))
	require.Equal(t, "1e-05", sake.PyFloat(0.00001))
}

func upload(t *testing.T, url, query, field string, data []byte) webtest.Response {
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	w, _ := mw.CreateFormFile(field, "upload.bin")
	w.Write(data)
	mw.Close()
	return webtest.Do(t, http.MethodPost, url+sake.UploadPath+query, b.String(), "Content-Type: "+mw.FormDataContentType())
}

func TestFiles(t *testing.T) {
	f := serve(t, sake.Options{FileRecords: map[int]sake.FileRecord{2110: {Table: "user_file_storage", NameField: "filename", NameValue: "MPStorage", IDField: "file_id"}}})
	res := upload(t, f.url, "?gameid=2110&pid=11", "MPStorage", []byte("save data"))
	require.Equal(t, http.StatusOK, res.Status)
	require.Equal(t, "1", res.Header.Get("Sake-File-Id"))
	require.Equal(t, "1", res.Header.Get("Sake-File-Result"))
	recs, err := f.store.SakeRecords(context.Background(), storage.SakeRecordQuery{GameID: 2110, Table: "user_file_storage"})
	require.NoError(t, err)
	require.Len(t, recs, 1)
	require.Equal(t, storage.SakeField{Type: "int", Value: "1"}, recs[0].Fields["file_id"])
	require.Equal(t, "MPStorage", recs[0].Fields["filename"].Value)
	res = upload(t, f.url, "?gameid=2110&pid=11", "MPStorage", []byte("newer"))
	require.Equal(t, "1", res.Header.Get("Sake-File-Id"))
	recs, _ = f.store.SakeRecords(context.Background(), storage.SakeRecordQuery{GameID: 2110, Table: "user_file_storage"})
	require.Len(t, recs, 1, "the hook updates the uploader's record")

	res = upload(t, f.url, "?gameid=2110", "MPStorage", []byte("x"))
	require.Equal(t, http.StatusBadRequest, res.Status)
	require.Equal(t, "0", res.Header.Get("Sake-File-Result"))

	res = webtest.Do(t, http.MethodGet, f.url+sake.DownloadPath+"?gameid=2110&pid=11&fileid=1", "")
	require.Equal(t, http.StatusOK, res.Status)
	require.Equal(t, "newer", res.Body)
	require.Equal(t, `attachment; filename="MPStorage"`, res.Header.Get("Content-Disposition"))
	require.Equal(t, "application/octet-stream", res.Header.Get("Content-Type"))
	res = webtest.Do(t, http.MethodGet, f.url+sake.DownloadPath+"?gameid=2110&pid=12&fileid=1", "")
	require.Equal(t, http.StatusNotFound, res.Status)
	res = webtest.Do(t, http.MethodGet, f.url+sake.DownloadPath+"?gameid=2110", "")
	require.Equal(t, http.StatusBadRequest, res.Status)
}
