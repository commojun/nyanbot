package nyanmcp

import (
	"bytes"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestLogToolCalls(t *testing.T) {
	var buf bytes.Buffer
	original := log.Writer()
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(original) })

	sender := &mockSender{}
	cs := connect(t, sender, []string{"main"})
	callSay(t, cs, "main", "ひみつの文面")
	if got := buf.String(); !strings.Contains(got, `tool="say"`) || !strings.Contains(got, "OK") {
		t.Errorf("success log = %q", got)
	}

	buf.Reset()
	sender.err = errors.New("line is down")
	callSay(t, cs, "main", "ひみつの文面")
	got := buf.String()
	if !strings.Contains(got, "failed") || !strings.Contains(got, "line is down") {
		t.Errorf("failure log = %q", got)
	}
	if strings.Contains(got, "ひみつ") {
		t.Errorf("message text must not be logged: %q", got)
	}
}
