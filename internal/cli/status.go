package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/Kut1nashi/wincafe/internal/power"
)

// StatusReport represents the output of `wincafe status`.
type StatusReport struct {
	Power            power.PowerStatus `json:"power"`
	BatteryMinutes   *uint32           `json:"battery_minutes,omitempty"`
	PowerRequests    string            `json:"power_requests,omitempty"`
	PowerRequestsErr string            `json:"power_requests_note,omitempty"`
}

// RunStatus executes the `status` subcommand.
func RunStatus(ctx context.Context, opts StatusOptions, backend power.PowerBackend, stdout, stderr io.Writer) int {
	st, err := backend.GetPowerStatus()
	if err != nil {
		if opts.JSON {
			_ = json.NewEncoder(stdout).Encode(map[string]string{"error": err.Error()})
		} else {
			fmt.Fprintf(stderr, "wincafe: %v\n", err)
		}
		return ExitRuntimeError
	}

	report := StatusReport{Power: st}
	if st.BatteryLifeKnown && st.BatteryLifeSeconds > 0 {
		mins := st.BatteryLifeSeconds / 60
		report.BatteryMinutes = &mins
	}

	if opts.Requests {
		summary, note := queryPowerRequests(ctx)
		report.PowerRequests = summary
		report.PowerRequestsErr = note
	}

	if opts.JSON {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(report)
		return ExitOK
	}

	fmt.Fprintf(stdout, "AC Power:      %s\n", st.ACLineLabel)
	if st.NoSystemBattery {
		fmt.Fprintf(stdout, "Battery:       none (desktop/no system battery)\n")
	} else if st.BatteryPercentOK {
		charging := ""
		if st.BatteryCharging {
			charging = " (charging)"
		}
		fmt.Fprintf(stdout, "Battery:       %d%%%s\n", st.BatteryPercent, charging)
	} else {
		fmt.Fprintf(stdout, "Battery:       unknown\n")
	}
	if report.BatteryMinutes != nil {
		fmt.Fprintf(stdout, "Remaining:     %d min\n", *report.BatteryMinutes)
	}
	saver := "off"
	if st.BatterySaverOn {
		saver = "on"
	}
	fmt.Fprintf(stdout, "Battery Saver: %s\n", saver)

	if opts.Requests {
		fmt.Fprintf(stdout, "\npowercfg /requests:\n")
		if report.PowerRequests != "" {
			fmt.Fprintf(stdout, "%s\n", report.PowerRequests)
		} else if report.PowerRequestsErr != "" {
			fmt.Fprintf(stdout, "%s\n", report.PowerRequestsErr)
		}
	}

	return ExitOK
}

func queryPowerRequests(ctx context.Context) (summary string, note string) {
	qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(qctx, "powercfg", "/requests")
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		lower := strings.ToLower(text)
		if strings.Contains(lower, "administrator") || strings.Contains(lower, "elevat") || strings.Contains(text, "管理员") {
			return "", "administrator elevation required for full powercfg /requests output"
		}
		if text != "" {
			return "", text
		}
		return "", fmt.Sprintf("unavailable (%v)", err)
	}
	return text, ""
}
