package peerchat_test

import (
	"crypto/md5"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/dead-game-entrepreneurs/reopenedspy/internal/protocol/peerchat"
	pc "github.com/dead-game-entrepreneurs/reopenedspy/internal/service/peerchat"
	"github.com/dead-game-entrepreneurs/reopenedspy/internal/service/stats"
)

func TestKeys(t *testing.T) {
	s := start(t, pc.Options{})
	a, b := s.dial(t), s.dial(t)
	a.register("Alice")
	b.register("Bob")
	a.send("JOIN #keys")
	a.until(" 366 ")
	a.send(`SETCKEY #keys Alice :\b_flags\s\other\x`)
	a.expect(`:s 702 #keys #keys Alice BCAST :\b_flags\s`)
	b.send("JOIN #keys")
	b.until(" 366 ")
	a.expect(":Bob!bob@* JOIN #keys")

	b.send(`GETCKEY #keys * 3 000 :\b_flags\username`)
	b.expect(`:s 702 Bob #keys Alice 3 :\s\alice`, `:s 702 Bob #keys Bob 3 :\\bob`, ":s 703 Bob #keys 3 :End of GETCKEY")
	b.send(`GETCKEY #keys Alice 6 000 :\b_*`)
	b.expect(`:s 702 Bob #keys Alice 6 :\b_flags\s`, ":s 703 Bob #keys 6 :End of GETCKEY")
	b.send(`SETCKEY #keys Alice :\b_x\1`)
	b.expect(":s 482 Bob #keys :You're not channel operator (Does not meet minimum rank)")
	b.send(`SETCHANKEY #keys :\b_k\v`)
	b.expect(":s 482 Bob #keys :You're not channel operator (Does not meet minimum rank)")
	b.send(`GETCHANKEY #keys 4 000 :\topic\limit\key`)
	b.expect(`:s 704 Bob #keys 4 :\\0\0`)
	b.send(`SETKEY :\b_stat\9`)
	b.sync()
	a.send(`GETKEY bob 5 000 :\b_stat\nick`)
	a.expect(`:s 700 Alice Bob Bob 5 :\9\Bob`)
	a.send(`GETKEY nobody 5 000 :\x`)
	a.expect(":s 401 Alice nobody :No such nick/channel")
}

func TestOperators(t *testing.T) {
	s := start(t, pc.Options{})
	admin, user := s.dial(t), s.dial(t)
	admin.register("Admin")
	admin.send("LOGIN 1 admin secret")
	admin.expect(":s 707 Admin 1 100", ":SERVER!SERVER@0.0.0.0 NOTICE Admin :Rights Granted")
	user.register("Tester")
	user.send("LOGIN 1 Tester wrong")
	user.expect(":s 708 Tester :Invalid login information (0)")
	sum := md5.Sum([]byte("secret"))
	user.send("LOGIN 1 * " + hex.EncodeToString(sum[:]) + " :Tester@mailbox")
	user.expect(":s 707 Tester 2 200")

	admin.send("JOIN #ops")
	admin.expect(":Admin!admin@127.0.0.1 JOIN #ops", ":s 331 Admin #ops :No topic set",
		":s 353 Admin = #ops :Admin ", ":s 366 Admin #ops :End of /NAMES list.",
		":SERVER!SERVER@0.0.0.0 MODE #ops +o Admin")
	user.send("JOIN #ops")
	user.expect(":Tester!tester@* JOIN #ops", ":s 331 Tester #ops :No topic set",
		":s 353 Tester = #ops :@Admin Tester ", ":s 366 Tester #ops :End of /NAMES list.")
	admin.expect(":Tester!tester@127.0.0.1 JOIN #ops")

	admin.send("MODE #ops +v Tester")
	admin.expect(":Admin!admin@127.0.0.1 MODE #ops +v Tester ")
	user.expect(":Admin!admin@* MODE #ops +v Tester ")
	admin.send("TOPIC #ops :Rules apply")
	admin.expect(":Admin!admin@127.0.0.1 TOPIC #ops :Rules apply")
	user.expect(":Admin!admin@* TOPIC #ops :Rules apply")
	user.send("TOPIC #ops")
	user.expect(":s 332 Tester #ops :Rules apply")
	assert.Regexp(t, `^:s 333 Tester #ops Admin \d+$`, user.line())

	admin.send("MODE #ops +b *@203.0.113.5")
	admin.expect(":SERVER!SERVER@0.0.0.0 MODE #ops +b *@203.0.113.5")
	user.expect(":SERVER!SERVER@* MODE #ops +b *@203.0.113.5")
	admin.send("MODE #ops b")
	assert.Regexp(t, `^:s 367 Admin #ops \*@203\.0\.113\.5 Admin \d+$`, admin.line())
	admin.expect(":s 368 Admin #ops :End of Channel Ban List")
	admin.send("MODE #ops -b 203.0.113.5")
	admin.expect(":SERVER!SERVER@0.0.0.0 MODE #ops -b *@203.0.113.5")
	user.expect(":SERVER!SERVER@* MODE #ops -b *@203.0.113.5")

	admin.send(`SETUSERMODE #ops \modeflags\b\profileid\200\comment\test`)
	admin.expect(":SERVER!SERVER@0.0.0.0 KICK #ops Tester :Banned")
	user.expect(":SERVER!SERVER@* KICK #ops Tester :Banned")
	assert.Regexp(t, `^:SERVER!SERVER@0\.0\.0\.0 PRIVMSG Admin :SETUSERMODE \\usermodeid\\1\\chanmask\\#ops\\modeflags\\b\\profileid\\200\\isGlobal\\1\\setbynick\\Admin\\setbypid\\100\\setbyhost\\127\.0\.0\.1\\comment\\test\\setondate\\\d\d/\d\d/\d{4} \d\d:\d\d$`, admin.line())
	user.send("JOIN #ops")
	user.expect(":s 474 Tester #ops :Cannot join channel (+b)")
	admin.send("LISTUSERMODES #ops")
	assert.Contains(t, admin.line(), `PRIVMSG Admin :LISTUSERMODE \usermodeid\1\chanmask\#ops`)
	admin.expect(`:SERVER!SERVER@0.0.0.0 PRIVMSG Admin :LISTUSERMODE \final\1`)
	admin.send("DELUSERMODE 1")
	admin.expect(":SERVER!SERVER@0.0.0.0 PRIVMSG Admin :Usermode deleted")
	admin.send("DELUSERMODE 1")
	admin.expect(":SERVER!SERVER@0.0.0.0 PRIVMSG Admin :Failed to delete usermode")
	user.send("JOIN #ops")
	user.until(" 366 ")
	admin.expect(":Tester!tester@127.0.0.1 JOIN #ops")

	admin.send(`SETUSERMODE #ops \modeflags\o\profileid\200\isGlobal\0`)
	admin.expect(":SERVER!SERVER@0.0.0.0 MODE #ops +o Tester")
	user.expect(":SERVER!SERVER@* MODE #ops +o Tester")
	assert.Contains(t, admin.line(), `SETUSERMODE \usermodeid\-2\chanmask\#ops\modeflags\o`)
	admin.send("DELUSERMODE -2")
	admin.expect(":SERVER!SERVER@0.0.0.0 MODE #ops -o Tester", ":SERVER!SERVER@0.0.0.0 PRIVMSG Admin :Usermode deleted")
	user.expect(":SERVER!SERVER@* MODE #ops -o Tester")

	admin.send("LUSERS")
	admin.expect(":s 251 Admin :There are 2 users")
	admin.send("WHOIS Tester")
	admin.expect(":s 311 Admin Tester tester 127.0.0.1 * :realname", ":s 319 Admin Tester :#ops",
		":s 318 Admin Tester :End of WHOIS list")
	admin.send("KILL Tester :spam")
	user.expect("ERROR: Closing Link: s (KILLED by Admin: spam)")
	admin.expect(":Tester!tester@127.0.0.1 QUIT :KILLED by Admin: spam")
}

func TestChanprops(t *testing.T) {
	s := start(t, pc.Options{})
	admin, user := s.dial(t), s.dial(t)
	admin.register("Admin")
	admin.send("LOGIN 1 Admin secret")
	admin.until("Rights Granted")
	user.register("Guest")

	admin.send(`SETCHANPROPS #persist* \topic\Hello\mode\zn\limit\5\entrymsg\Welcome`)
	admin.expect(`:SERVER!SERVER@0.0.0.0 PRIVMSG Admin :SETCHANPROPS \id\1\final\1`)
	user.send("LIST #persist*")
	user.expect(":s 321 Guest Channel :Users Name", ":s 322 Guest #persist* 0 :Hello", ":s 323 Guest :End of /LIST")
	user.send("JOIN #persistRoom")
	user.expect(":Guest!guest@* JOIN #persistroom", ":s 332 Guest #persistroom :Hello")
	assert.Regexp(t, `^:s 333 Guest #persistroom SERVER \d+$`, user.line())
	user.expect(":s 353 Guest = #persistroom :Guest ", ":s 366 Guest #persistroom :End of /NAMES list.",
		":SERVER!SERVER@* NOTICE #persistroom :Welcome")
	user.send("MODE #persistroom")
	user.expect(":s 324 Guest #persistroom +nzl 5")
	user.line()
	user.send("LIST * k")
	user.expect(":s 321 Guest Channel :Users Name", `:s 322 Guest #persistroom 1 :\topic\Hello\limit\5`,
		`:s 322 Guest #persist* 0 :\topic\Hello\limit\5`, ":s 323 Guest :End of /LIST")

	admin.send(`SETCHANPROPS #persist* \topic\Changed\mode\n\kickexisting\0`)
	user.expect(":s TOPIC #persistroom :Changed", ":SERVER!SERVER@* MODE #persistroom -l",
		":SERVER!SERVER@* MODE #persistroom -z")
	admin.until("SETCHANPROPS")
	admin.send("LISTCHANPROPS #PERSIST*")
	assert.Contains(t, admin.line(), `LISTCHANPROPS \id\1\chanmask\#persist*\password\\entrymsg\\comment\\groupname\\limit\0\modeflags\1\onlyOwner\0\topic\Changed\setByNick\Admin`)
	admin.expect(`:SERVER!SERVER@0.0.0.0 PRIVMSG Admin :LISTCHANPROPS \final\1`)
	admin.send(`SETCHANPROPS #persist* \kickexisting\1`)
	user.expect(":SERVER!SERVER@* KICK #persistroom Guest :Channel Reset")
	admin.until("SETCHANPROPS")
	admin.send("DELCHANPROPS #persist*")
	admin.send("LISTCHANPROPS #persist*")
	admin.expect(`:SERVER!SERVER@0.0.0.0 PRIVMSG Admin :LISTCHANPROPS \final\1`)
}

func TestFloodAndTimeouts(t *testing.T) {
	s := start(t, pc.Options{RegistrationTimeout: 300 * time.Millisecond, PingInterval: 200 * time.Millisecond,
		Tick: 50 * time.Millisecond})
	idle := s.dial(t)
	pinged := s.dial(t)
	pinged.register("Pinged")
	lines := idle.until("ERROR")
	assert.Equal(t, "ERROR: Closing Link: s (Registration Timeout)", lines[len(lines)-1])
	assert.Regexp(t, `^PING  :[0-9A-Za-z]{8}$`, pinged.line())

	f := s.dial(t)
	f.register("Flooder")
	for range 40 {
		f.send("LIST")
	}
	lines = f.until("ERROR: Closing Link")
	assert.Equal(t, "ERROR: Closing Link: s (Excess flood)", lines[len(lines)-1])
	warned := false
	for _, l := range lines {
		warned = warned || strings.HasPrefix(l, ":SERVER!SERVER@* PRIVMSG Flooder :Excess Flood: ")
	}
	assert.True(t, warned)
}

func cryptClient(t *testing.T, s *server) *client {
	c := s.dial(t)
	c.send("CRYPT des 1 gmtest")
	f := strings.Fields(c.line())
	c.out = peerchat.NewCipher([]byte(f[3]), []byte("HA6zkS"))
	c.in = peerchat.NewCipher([]byte(f[4]), []byte("HA6zkS"))
	return c
}

func TestReport(t *testing.T) {
	s := start(t, pc.Options{})
	c := cryptClient(t, s)
	c.register("Tester")
	c.send("LOGINPREAUTH tok chal")
	c.expect(":s 707 Tester 2 200")
	c.send("JOIN #GPG!2")
	c.until(" 366 ")
	c.send(`GETCHANKEY #gpg!2 1 000 :\groupname`)
	c.expect(`:s 704 Tester #gpg!2 1 :\Newbies`)
	d := cryptClient(t, s)
	d.register("Host")
	d.send("JOIN #GSP!gmtest!Room1")
	d.until(" 366 ")
	d.send("JOIN #lobby")
	d.until(" 366 ")
	plain := s.dial(t)
	plain.register("NoGame")
	plain.send("JOIN #lobby")
	plain.until(" 366 ")

	s.rt.Mu.Lock()
	r := stats.NewReport()
	s.svc.Report(r)
	s.rt.Mu.Unlock()
	assert.Equal(t, []string{"gmtest"}, r.Games())
	title := r.Title("gmtest", "Test", "pc")
	assert.Equal(t, 2, title.PlayersOnline, "CRYPT users of the game are online")
	assert.Zero(t, title.PlayersInLobbies, "chat rooms are not hosted games")
	assert.Empty(t, title.Lobbies)
}

// overlay serves fixed keys for profile 42, as the Peer SDK names it in the
// username ("X<ip>X|42").
type overlay map[string]string

func (o overlay) ChannelKeys(_, profileID int) map[string]string {
	if profileID == 42 {
		return o
	}
	return nil
}

func TestKeyOverlay(t *testing.T) {
	s := startWith(t, pc.Options{}, func(d *pc.Deps) { d.KeyOverlay = overlay{"b_0_2": "7", "b_0_0": "1"} })
	a, b := s.dial(t), s.dial(t)
	a.send("NICK Alice")
	a.send("USER XaaaaaaaaX|42 127.0.0.1 s :realname")
	a.until(" 377 ")
	b.register("Bob")
	a.send("JOIN #keys")
	a.until(" 366 ")
	b.send("JOIN #keys")
	b.until(" 366 ")
	a.until(" JOIN #keys")

	// The client publishes its stale sign-in copy; the server keeps current values.
	a.send(`SETCKEY #keys Alice :\b_0_0\-1\b_0_2\0\b_cl\MKE`)
	a.expect(`:s 702 #keys #keys Alice BCAST :\b_0_0\1\b_0_2\7\b_cl\MKE`)
	b.expect(`:s 702 #keys #keys Alice BCAST :\b_0_0\1\b_0_2\7\b_cl\MKE`)
	b.send(`GETCKEY #keys * 3 000 :\b_0_0\b_0_2\b_cl\b_1_0`)
	b.expect(`:s 702 Bob #keys Alice 3 :\1\7\MKE\`, `:s 702 Bob #keys Bob 3 :\\\\`, ":s 703 Bob #keys 3 :End of GETCKEY")
	b.send(`GETCKEY #keys Alice 4 000 :\b_0_*`)
	b.expect(`:s 702 Bob #keys Alice 4 :\b_0_0\1\b_0_2\7`, ":s 703 Bob #keys 4 :End of GETCKEY")

	// Bob has no profile in his username, so his keys are his own.
	b.send(`SETCKEY #keys Bob :\b_0_2\3`)
	b.expect(`:s 702 #keys #keys Bob BCAST :\b_0_2\3`)
}
