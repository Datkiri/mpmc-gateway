package main

// Console bridge primitives.
//
// BDS 1.26.60 refuses every privileged command from an offline client identity
// (empty XUID), so the interaction matrix cannot stage blocks/entities through
// player-origin /setblock, /give or /summon. The lab solution is a BDS stdin
// console bridge (a bridge.ps1 + send.ps1 pair you run next to your BDS).
// `console` drives that bridge INLINE from a script line, so item
// provisioning happens while the client session is live instead of relying on
// an external operator timing a separate PowerShell call.
//
// Contract measured by bds-bridge 2026-12-04:
//   - console origin has no notion of @s or relative coords — name the player
//     literally, e.g. `give "BridgeMat" oak_log 64`.
//   - console `setblock`/`summon` DO work at absolute coords, but only while a
//     live player session is connected. With no player (ghost session) BDS
//     answers "Cannot place block outside of the world". The live probe logged
//     "Block placed" / "Object successfully summoned" (bds-stdout-probe2.log
//     lines 49/50). Stage blocks/entities INSIDE the live provision window.
//   - console-origin commands emit NO player CommandOutput packet. Assert
//     give_seen / inventory_stacks / ITEM_VISIBLE instead.
//   - PowerShell's `-File` binding STRIPS embedded quotes from an argument, so
//     the line is passed in XVER_CONSOLE_LINE and send.ps1 reads the env var.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

func (s *session) runConsoleCommand(line string) result {
	const cmd = "console"
	if err := s.requireJoined(cmd); err != nil {
		return errResult(cmd, err)
	}
	bridge := s.cfg.consoleBridge
	if bridge == "" {
		return errResult(cmd, fmt.Errorf("console needs -console-bridge <path to send.ps1>"))
	}
	if strings.TrimSpace(line) == "" {
		return errResult(cmd, fmt.Errorf("console needs a message"))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	proc := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile", "-ExecutionPolicy", "Bypass", "-File", bridge)
	// PowerShell -File strips embedded quotes when binding a positional script
	// argument (measured 2026-12-04 with echo-arg.ps1: `give "BridgeMat" oak_log
	// 64` arrived as `give BridgeMat oak_log 64`). Passing the line in the
	// environment preserves it byte for byte.
	proc.Env = append(os.Environ(), "XVER_CONSOLE_LINE="+line)
	out, err := proc.CombinedOutput()
	if err != nil {
		return errResult(cmd, fmt.Errorf("console bridge failed: %v (%s)", err, strings.TrimSpace(string(out))))
	}
	reply := strings.TrimSpace(string(out))
	if !strings.HasPrefix(reply, "OK") && !strings.HasPrefix(reply, "PONG") {
		return errResult(cmd, fmt.Errorf("console bridge reply %q for %q", reply, line))
	}
	return okResult(cmd, fmt.Sprintf("console %q -> %s", line, reply))
}
