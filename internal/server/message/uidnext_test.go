package message_test

import (
	"fmt"
	"strings"
	"testing"

	"raven/internal/db"
	"raven/internal/server"
)

// A COPY takes its UID from the destination's uid_next, so a later APPEND, which takes its UID
// from the same counter, cannot be handed the UID the copy already used. The copy used to number
// itself MAX(uid)+1 and leave uid_next alone, so the append collided with it.
func TestCopyAdvancesUIDNextSoAppendDoesNotCollide(t *testing.T) {
	srv := server.SetupTestServerSimple(t)
	database := server.GetDatabaseFromServer(srv)
	state := server.SetupAuthenticatedState(t, srv, "uidnextuser")

	for i := 1; i <= 3; i++ {
		server.InsertTestMail(t, database, "uidnextuser", fmt.Sprintf("m%d", i), "s@example.com", "uidnextuser@localhost", "INBOX")
	}
	dbManager := srv.GetDBManager().(*db.DBManager)
	inboxID, err := server.GetMailboxID(t, dbManager, state.UserID, "INBOX")
	if err != nil {
		t.Fatalf("INBOX: %v", err)
	}
	state.SelectedMailboxID = inboxID

	copyConn := server.NewMockConn()
	srv.HandleCopy(copyConn, "C1", []string{"COPY", "1", "Trash"}, state)
	if got := copyConn.GetWrittenData(); !strings.Contains(got, "C1 OK") {
		t.Fatalf("COPY: %s", got)
	}

	// The APPEND is the second writer in Trash and must not be given the copy's UID.
	appendConn := server.NewMockConn()
	body := "From: sender@example.com\r\nSubject: appended\r\n\r\nbody\r\n"
	cmd := fmt.Sprintf("A1 APPEND Trash {%d}", len(body))
	appendConn.AddReadData(body)
	srv.HandleAppend(appendConn, "A1", strings.Fields(cmd), cmd, state)
	got := appendConn.GetWrittenData()
	if strings.Contains(got, "UNIQUE constraint") {
		t.Fatalf("APPEND collided with the copy's UID: %s", got)
	}
	if !strings.Contains(got, "A1 OK") {
		t.Fatalf("APPEND: %s", got)
	}
}

// The copy of a message into the mailbox it already lives in takes a UID above the highest one
// ever issued there, so a UID handed out before an expunge is never issued again.
func TestCopyAfterExpungeDoesNotReuseTheExpungedUID(t *testing.T) {
	srv := server.SetupTestServerSimple(t)
	database := server.GetDatabaseFromServer(srv)
	state := server.SetupAuthenticatedState(t, srv, "uidreuseuser")

	for i := 1; i <= 3; i++ {
		server.InsertTestMail(t, database, "uidreuseuser", fmt.Sprintf("m%d", i), "s@example.com", "uidreuseuser@localhost", "INBOX")
	}
	dbManager := srv.GetDBManager().(*db.DBManager)
	inboxID, err := server.GetMailboxID(t, dbManager, state.UserID, "INBOX")
	if err != nil {
		t.Fatalf("INBOX: %v", err)
	}
	state.SelectedMailboxID = inboxID

	expungeConn := server.NewMockConn()
	srv.HandleStore(expungeConn, "S1", []string{"S1", "STORE", "3", "+FLAGS", "(\\Deleted)"}, state)
	srv.HandleExpunge(expungeConn, "E1", []string{"E1", "EXPUNGE"}, state)

	copyConn := server.NewMockConn()
	srv.HandleCopy(copyConn, "C2", []string{"COPY", "1", "INBOX"}, state)
	if got := copyConn.GetWrittenData(); !strings.Contains(got, "C2 OK") {
		t.Fatalf("COPY: %s", got)
	}

	userDB, err := dbManager.GetUserDB("uidreuseuser@localhost")
	if err != nil {
		t.Fatalf("user db: %v", err)
	}
	var uid int64
	if err := userDB.QueryRow(`
		SELECT MAX(uid) FROM message_mailbox WHERE mailbox_id = ?
	`, inboxID).Scan(&uid); err != nil {
		t.Fatalf("max uid: %v", err)
	}
	if uid != 4 {
		t.Errorf("the copy took UID %d, want 4: UID 3 was expunged and must not be handed out again", uid)
	}
}
