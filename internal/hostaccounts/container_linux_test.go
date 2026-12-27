package hostaccounts

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestContainerStatusAndPorts(t *testing.T) {
	for out, want := range map[string]ContainerStatus{
		"ActiveState=active\nNRestarts=2\nMainPID=77\nExecMainStatus=0\nStateChangeTimestamp=@1798373809\n":    {State: "running", Restarts: 2, Since: 1798373809},
		"ActiveState=activating\nNRestarts=0\nMainPID=0\nExecMainStatus=0\nStateChangeTimestamp=@5\n":          {State: "starting", Since: 5},
		"MainPID=0\nNRestarts=1\nExecMainStatus=1\nActiveState=activating\nStateChangeTimestamp=@1798373809\n": {State: "failing", Restarts: 1, ExitStatus: 1, Since: 1798373809},
		"ActiveState=failed\nNRestarts=300\nMainPID=0\nExecMainStatus=1\nStateChangeTimestamp=@5\n":            {State: "given_up", Restarts: 300, ExitStatus: 1, Since: 5},
		"ActiveState=inactive\nNRestarts=0\nMainPID=0\nExecMainStatus=0\nStateChangeTimestamp=\n":              {State: "stopped"},
		"": {State: "stopped"},
	} {
		if got, _ := readUnitStatus([]byte(out)); got.State != want.State || got.Restarts != want.Restarts || got.ExitStatus != want.ExitStatus || got.Since != want.Since {
			t.Errorf("%q: %+v", out, got)
		}
	}
	table := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0BB8 00000000:0000 0A 00000000:00000000 00:00000000 00000000 20000        0 1
   1: 0100007F:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000 20000        0 1
   2: 0F02000A:1F90 00000000:0000 0A 00000000:00000000 00:00000000 00000000 20000        0 1
   3: 0100007F:1F91 0100007F:0050 01 00000000:00000000 00:00000000 00000000 20000        0 1
`
	table6 := `  sl  local_address                         remote_address                        st
   0: 00000000000000000000000000000000:0BB9 00000000000000000000000000000000:0000 0A 0
   1: 00000000000000000000000001000000:0BBA 00000000000000000000000000000000:0000 0A 0
`
	// 10.0.2.15:8080 and [::1]:3002 listen where the web server's way in does not go.
	if got := append(readListeners(strings.NewReader(table)), readListeners(strings.NewReader(table6))...); !slices.Equal(got, []int{3000, 80, 3001}) {
		t.Fatalf("listening ports %v", got)
	}
}

// A process of the website's user can hold another one, so that it does not end
// when it is asked to: a stop that is late kills them all and goes on.
func TestContainerStopKillsWhatIsLate(t *testing.T) {
	for name, c := range map[string]struct {
		codes []int // of each stop; -1 is one that is not done in its time
		want  []string
		fails bool
	}{
		"in time":     {[]int{0}, []string{"stop"}, false},
		"not loaded":  {[]int{5}, []string{"stop"}, false},
		"late":        {[]int{-1, 0}, []string{"stop", "kill --signal=SIGKILL", "everything of the website", "stop"}, false},
		"refused":     {[]int{1, 0}, []string{"stop", "kill --signal=SIGKILL", "everything of the website", "stop"}, false},
		"never stops": {[]int{-1, -1}, []string{"stop", "kill --signal=SIGKILL", "everything of the website", "stop"}, true},
	} {
		var did []string
		units := " -- sifruno-app-20000.socket sifruno-app-web-20000.service sifruno-app-20000.service"
		err := stopUnits(20000, func(limit time.Duration, args ...string) (int, error) {
			line, ok := strings.CutSuffix(strings.Join(args, " "), units)
			if !ok || limit <= 0 || limit > time.Minute {
				t.Errorf("%s: systemctl %q within %v", name, args, limit)
			}
			did = append(did, line)
			if line != "stop" {
				return 0, nil
			}
			code := c.codes[0]
			c.codes = c.codes[1:]
			if code < 0 {
				return -1, errCommandStopped
			}
			return code, nil
		}, func() { did = append(did, "everything of the website") })
		if !slices.Equal(did, c.want) || (err != nil) != c.fails {
			t.Errorf("%s: did %q, %v", name, did, err)
		}
	}
}

func TestContainerLogLines(t *testing.T) {
	raw := `{"__REALTIME_TIMESTAMP":"1798373809000001","MESSAGE":"listening on 3000\u001b[31m red","_BOOT_ID":"x"}
{"__REALTIME_TIMESTAMP":"1798373809000002","MESSAGE":[104,105,7,255]}
{"__REALTIME_TIMESTAMP":"1798373809000003","MESSAGE":null}
not JSON
{"__REALTIME_TIMESTAMP":"1798373809000004","MESSAGE":"` + strings.Repeat("é", maxLogText) + `"}
`
	got := readJournal([]byte(raw))
	if len(got) < 3 || !got[0].At.Equal(time.UnixMicro(1798373809000001)) || strings.ContainsRune(got[0].Text, 0x1b) || !strings.HasPrefix(got[0].Text, "listening on 3000") || !strings.HasPrefix(got[1].Text, "hi") {
		t.Fatalf("%q", got)
	}
	last := got[len(got)-1].Text
	if len(last) > maxLogText+3 || !strings.HasSuffix(last, "…") {
		t.Fatalf("a long line of %d bytes", len(last))
	}
	if b, err := json.Marshal(got); err != nil || strings.Contains(string(b), "ufffd") {
		t.Fatal("lines that are not text", err)
	}
}
