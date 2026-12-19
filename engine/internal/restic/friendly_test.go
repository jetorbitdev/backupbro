package restic

import (
	"strings"
	"testing"
)

func TestFriendlyMessage(t *testing.T) {
	got := friendlyMessage(`{"message_type":"exit_error","code":1,"message":"Fatal: unable to open repository at s3:x: s3.getCredentials: no credentials found."}`)
	if !strings.HasPrefix(got, "Kredensial storage belum diisi. Detail: unable to open repository") {
		t.Fatalf("got %q", got)
	}
	if got := friendlyMessage("Fatal: something else"); got != "something else" {
		t.Fatalf("got %q", got)
	}
}
