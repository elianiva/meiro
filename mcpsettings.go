package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/elianiva/meiro/m3"
)

type mcpLaunch struct {
	Command string   `json:"command"`
	Args    []string `json:"args"`
}

func mcpLaunchFor(executable, platform, flatpakID, appImage string) mcpLaunch {
	if platform == "linux" {
		if flatpakID == "com.elianiva.meiro" {
			return mcpLaunch{"flatpak", []string{"run", "--command=meiro", flatpakID, "--mcp"}}
		}
		if filepath.IsAbs(appImage) {
			executable = appImage
		}
	}
	return mcpLaunch{executable, []string{"--mcp"}}
}

func (launch mcpLaunch) config() string {
	data, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]mcpLaunch{"meiro": launch}}, "", "  ")
	return string(data)
}

func (launch mcpLaunch) setupPrompt() string {
	return fmt.Sprintf(`Connect my running Meiro desktop app to this client as a local stdio MCP server named meiro.

Meiro must be open with Settings > Desktop > AI control switched on. When signed in, AI control also allows library and playlist tools. Ask me before changing my library or playlists. If I need to open Meiro, turn it on, or approve the server in this client, ask me to do it.

Use this client's standard way to add a local stdio MCP server. In Claude Code, use user scope. Adapt the config below to this client's format. Preserve the command and argument array exactly.

%s

Add or update only the meiro entry. If you cannot change the config, show me what to add and where to put it. If the meiro tools are already available, list them. If not, tell me to reload MCP servers or start a new session. Then wait for me to ask before calling a tool. Clear upcoming tracks only if I explicitly ask, then pass confirm: true.`, launch.config())
}

func (a *app) mcpSetting() {
	control := settingSignal(a, func() bool { return a.settings.MCPControl }, func(on bool) {
		a.settings.MCPControl = on
		a.mcpLibrarySettingsChanged()
		a.saveSettings()
		a.syncMCP()
		a.touch(a.t.mcp)
	})
	ui.Column().Key("ai-control").Style(s.Gap(8)).Children(func() {
		ui.Row().Style(s.Gap(16), s.Align(s.Center), s.Padding(8, 0)).Children(func() {
			settingLabel("AI control", "Allow local MCP clients to search, control playback, and edit the queue. When you sign in, clients can rate tracks, read private playlists and saved albums, create private playlists, add tracks, and save collections. Your AI service may receive these details.").Style(s.Grow(1))
			m3.Switch(control, "Allow AI control")
		})
		region(a, "the AI control details", func() bool { a.t.settings.Get(); return a.settings.MCPControl }, func(on bool) {
			if on {
				ui.Column().Style(s.Gap(8)).Children(func() {
					region(a, "the AI control status", func() uint64 { return a.t.mcp.Get() }, func(uint64) { a.mcpStatus() })
					a.mcpSetup()
				})
			}
		})
	})
}

func (a *app) mcpStatus() {
	sc := m3.Live()
	problem := a.mcpError
	if a.mcp != nil {
		problem = a.mcp.Failure()
	}
	ui.Column().Style(s.Gap(8)).Children(func() {
		if problem != "" {
			m3.Text(m3.BodySmall, "Could not listen for MCP clients. "+firstLine(problem)).Style(s.TextColor(sc.Error), s.MaxLines(3))
			m3.Button(m3.ButtonSpec{Label: "Retry", Kind: m3.TextOnly, Key: "mcp-retry", OnClick: a.on(func() {
				a.syncMCP()
				a.touch(a.t.mcp)
			})})
		} else if a.mcp != nil {
			clients := a.mcp.Clients()
			label := "clients"
			if clients == 1 {
				label = "client"
			}
			m3.Text(m3.BodySmall, fmt.Sprintf("Listening · %d connected %s", clients, label)).Style(s.TextColor(sc.OnSurfaceVariant))
		}
		if !a.mcpLastAt.IsZero() {
			action := a.mcpLastTool
			if a.mcpLastFailed {
				action += " (failed)"
			}
			m3.Text(m3.BodySmall, "Last agent action · "+action+" · "+a.mcpLastAt.Format("15:04:05")).Style(s.TextColor(sc.OnSurfaceVariant))
		}
	})
}

func (a *app) mcpSetup() {
	c := ui.Current()
	sc := m3.Live()
	executable, err := os.Executable()
	if err != nil {
		m3.Text(m3.BodySmall, "Could not find Meiro's executable for setup.").Style(s.TextColor(sc.Error))
		return
	}
	launch := mcpLaunchFor(executable, runtime.GOOS, os.Getenv("FLATPAK_ID"), os.Getenv("APPIMAGE"))
	advanced := settingSignal(a, func() bool { return a.mcpAdvanced }, func(on bool) { a.mcpAdvanced = on }, a.t.mcp)
	m3.Text(m3.BodySmall, "Paste the setup prompt into your agent. Keep Meiro open while you connect.").Style(s.TextColor(sc.OnSurfaceVariant))
	ui.Row().Style(s.Gap(8)).Children(func() {
		m3.Button(m3.ButtonSpec{Label: "Copy setup prompt", Icon: m3.IconCopy, Kind: m3.Tonal, Key: "mcp-prompt", OnClick: func() {
			c.Clipboard().SetText(launch.setupPrompt())
			c.Toast("Setup prompt copied")
		}})
		var toggle ui.Element
		region(a, "the advanced button", func() bool { return advanced.Get() }, func(open bool) {
			toggle = m3.Button(m3.ButtonSpec{Label: "Advanced", Icon: advancedIcon(open), Kind: m3.TextOnly, Key: "mcp-advanced", OnClick: func() {
				a.mcpAdvanced = !a.mcpAdvanced
				advanced.Set(a.mcpAdvanced)
				ui.Flush()
				toggle.Focus() // the button is made anew with its icon; keep the focus on it
			}})
		})
	})
	ui.Show(advanced, func() {
		config := launch.config()
		ui.Column().Style(s.Gap(8)).Children(func() {
			m3.Text(m3.BodySmall, "Add meiro as a local stdio server in your client's MCP settings.").Style(s.TextColor(sc.OnSurfaceVariant))
			m3.Button(m3.ButtonSpec{Label: "Copy JSON config", Icon: m3.IconCopy, Kind: m3.Tonal, Key: "mcp-json", OnClick: func() {
				c.Clipboard().SetText(config)
				c.Toast("JSON config copied")
			}})
			ui.Column().Key("mcp-config").Style(s.Padding(12, 16), s.Radius(m3.Large), s.Background(sc.SurfaceContainerHighest)).Children(func() {
				m3.Text(m3.BodyMedium, config).Style(s.TextColor(sc.OnSurface)).Selectable()
			})
		})
	})
}
