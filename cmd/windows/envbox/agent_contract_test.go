//go:build windows

package main

import "testing"

func TestAgentAndMenuActionsNeedNoVault(t *testing.T) {
	t.Setenv("USERPROFILE", t.TempDir())
	app := new(App)
	result, err := app.Dispatch("agent-status", "")
	if err != nil || !result.OK || result.AgentSetup == nil || len(result.AgentSetup.Targets) != 3 || result.State != nil {
		t.Fatal(result, err)
	}
	result, err = app.Dispatch("install-agent-skill", `{"agent":"../custom","destination":"arbitrary"}`)
	if err != nil || result.OK || result.AgentSetup == nil {
		t.Fatal(result, err)
	}
	var flags menuState
	app.setMenuState = func(s menuState) { flags = s }
	result, err = app.Dispatch("menu-state", `{"ready":true,"canApply":false,"canExport":true}`)
	if err != nil || !result.OK || !flags.Ready || flags.CanApply || !flags.CanExport {
		t.Fatal(flags, result, err)
	}
}
