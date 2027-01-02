package main

import "testing"

func TestPanelRestart(t *testing.T) {
	if restart, asked := panelRestart(false); restart != nil || asked != nil {
		t.Fatal("without systemd nothing would start the panel again")
	}
	restart, asked := panelRestart(true)
	select {
	case <-asked:
		t.Fatal("nobody asked")
	default:
	}
	restart()
	restart() // a second press before the panel has stopped
	<-asked
}
