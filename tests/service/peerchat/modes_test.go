package peerchat_test

import (
	"testing"

	pc "github.com/dead-game-entrepreneurs/reopenedspy/internal/service/peerchat"
)

func TestChannelModes(t *testing.T) {
	s := start(t, pc.Options{})
	admin, guest, third := s.dial(t), s.dial(t), s.dial(t)
	admin.register("Admin")
	admin.send("LOGIN 1 Admin secret")
	admin.until("Rights Granted")
	guest.register("Guest")
	third.register("Third")
	admin.send("JOIN #m")
	admin.until("MODE #m +o Admin")

	admin.send("MODE #m +ntk secret")
	admin.expect(":Admin!admin@127.0.0.1 MODE #m +ntk secret")
	guest.send("JOIN #m")
	guest.expect(":s 475 Guest #m :Cannot join channel (+k)")
	guest.send("JOIN #m wrong")
	guest.expect(":s 475 Guest #m :Cannot join channel (+k)")
	guest.send("JOIN #m secret")
	guest.until(" 366 ")
	admin.expect(":Guest!guest@127.0.0.1 JOIN #m")
	admin.send("MODE #m +l 2")
	admin.expect(":Admin!admin@127.0.0.1 MODE #m +l 2")
	guest.expect(":Admin!admin@* MODE #m +l 2")
	third.send("JOIN #m secret")
	third.expect(":s 471 Third #m :Cannot join channel (+l)")
	admin.send("MODE #m -k")
	admin.expect(":Admin!admin@127.0.0.1 MODE #m -k")
	guest.expect(":Admin!admin@* MODE #m -k")
	third.send("PRIVMSG #m :outside")
	third.expect(":s 404 Third #m :Cannot send to channel")

	guest.send("MODE Guest +q")
	guest.send("MODE Guest")
	guest.expect(":s 221 Guest +q")
	admin.send("PRIVMSG #m :unheard")
	admin.sync()
	guest.send("MODE Guest -q")
	guest.expect(":s 353 Guest = #m :@Admin Guest ", ":s 366 Guest #m :End of /NAMES list.")
	guest.send("MODE Guest -g")
	guest.send("MODE Guest")
	guest.expect(":s 221 Guest +")

	admin.send("MODE #m +p")
	admin.until("MODE #m +p")
	guest.expect(":Admin!admin@* MODE #m +p")
	third.send("LIST")
	third.expect(":s 321 Third Channel :Users Name", ":s 323 Third :End of /LIST")

	admin.send("KICK #m Guest :one word")
	admin.expect(":Admin!admin@127.0.0.1 KICK #m Guest :one word")
	guest.expect(":Admin!admin@* KICK #m Guest :one word")
	guest.send("NAMES #m")
	guest.expect(":s 366 Guest #m :End of /NAMES list.")
}

func TestNickOwnershipAndDisconnect(t *testing.T) {
	s := start(t, pc.Options{})
	squatter, owner := s.dial(t), s.dial(t)
	squatter.register("Tester")
	owner.register("Other")
	owner.send("NICK *")
	owner.expect(":s 709 Other :No uniquenick registered")
	owner.send("LOGIN 1 Tester secret")
	owner.expect(":s 707 Other 2 200")
	owner.send("NICK tester")
	squatter.expect("ERROR: Closing Link: s (Duplicate Login)")
	owner.expect(":Other!other@* NICK :tester")
	owner.send("NICK *")
	owner.expect(":tester!other@* NICK :Tester-gs")

	peer := s.dial(t)
	peer.register("Peer")
	owner.send("JOIN #bye")
	owner.until(" 366 ")
	peer.send("JOIN #bye")
	peer.until(" 366 ")
	owner.expect(":Peer!peer@* JOIN #bye")
	peer.conn.Close()
	owner.expect(":Peer!peer@* QUIT :Client Exited")
}
