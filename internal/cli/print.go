package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	v1 "github.com/sugarraysam/gpuzap/api/v1"
)

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func newTable(w io.Writer, header ...string) *tabwriter.Writer {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, strings.Join(header, "\t"))
	return tw
}

func row(tw io.Writer, cols ...string) { fmt.Fprintln(tw, strings.Join(cols, "\t")) }

func printGPUs(w io.Writer, items []v1.GPUStatus, wide bool) error {
	header := []string{"NAME", "BDF", "MODEL", "STATUS", "HOLDERS"}
	if wide {
		header = append(header, "UUID", "EVICTED", "FAULTS")
	}
	tw := newTable(w, header...)
	for _, s := range items {
		cols := []string{s.Name(), string(s.BDF), s.Model, s.Status(), holderSummary(s.Holders)}
		if wide {
			cols = append(cols, s.UUID, orNone(evictedUnits(s.Evictions)), orNone(strings.Join(s.Faults, "; ")))
		}
		row(tw, cols...)
	}
	return tw.Flush()
}

func holderSummary(hs []v1.HolderStatus) string {
	blocking := 0
	for _, h := range hs {
		if h.Decision.Action == v1.ActionBlock {
			blocking++
		}
	}
	if blocking == 0 {
		return strconv.Itoa(len(hs))
	}
	return fmt.Sprintf("%d (%d blocking)", len(hs), blocking)
}

func printHolders(w io.Writer, hs []v1.HolderStatus, wide bool) error {
	header := []string{"GPUS", "PID", "COMM", "OWNER", "KIND", "ACTION"}
	if wide {
		header = append(header, "DEVICES", "REASON")
	}
	tw := newTable(w, header...)
	for _, h := range hs {
		cols := []string{strings.Join(h.GPUs, ","), pid(h.Holder), h.Comm, h.Owner(), string(h.Decision.Kind), string(h.Decision.Action)}
		if wide {
			cols = append(cols, devPaths(h.CharDevs), h.Decision.Reason)
		}
		row(tw, cols...)
	}
	return tw.Flush()
}

func printDescribe(w io.Writer, s v1.GPUStatus) error {
	tw := tabwriter.NewWriter(w, 0, 0, 1, ' ', 0)
	field := func(k, v string) { fmt.Fprintf(tw, "%s:\t%s\n", k, v) }
	field("Name", s.Name())
	field("BDF", string(s.BDF))
	field("UUID", s.UUID)
	field("Model", s.Model)
	field("Vendor", s.Vendor)
	field("Status", s.Status())
	cordon := "<none>"
	if s.Cordon != nil {
		cordon = fmt.Sprintf("since %s (%s)", s.Cordon.Since.Format(time.RFC3339), orNone(s.Cordon.Reason))
	}
	field("Cordoned", cordon)
	field("Faults", orNone(strings.Join(s.Faults, "; ")))
	field("Devices", devPaths(s.CharDevs))
	field("Shared", devPaths(s.Shared))
	if err := tw.Flush(); err != nil {
		return err
	}

	fmt.Fprintln(w, "Settings:")
	keys := make([]string, 0, len(s.Settings))
	for k := range s.Settings {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	tw = tabwriter.NewWriter(w, 0, 0, 1, ' ', 0)
	for _, k := range keys {
		fmt.Fprintf(tw, "  %s:\t%s\n", k, s.Settings[k])
	}
	if err := tw.Flush(); err != nil {
		return err
	}

	fmt.Fprintln(w, "Holders:")
	if len(s.Holders) == 0 {
		fmt.Fprintln(w, "  <none>")
	} else {
		err := indented(w, func(w io.Writer) error {
			tw := newTable(w, "PID", "COMM", "OWNER", "KIND", "ACTION", "REASON")
			for _, h := range s.Holders {
				row(tw, pid(h.Holder), h.Comm, h.Owner(), string(h.Decision.Kind), string(h.Decision.Action), h.Decision.Reason)
			}
			return tw.Flush()
		})
		if err != nil {
			return err
		}
	}

	fmt.Fprintln(w, "Evicted:")
	if len(s.Evictions) == 0 {
		fmt.Fprintln(w, "  <none>")
	}
	for _, ev := range s.Evictions {
		fmt.Fprintf(w, "  unit/%s since %s (restarted on uncordon)\n", ev.Unit, ev.At.Format(time.RFC3339))
	}
	return nil
}

func printReport(w io.Writer, r v1.Report) {
	if r.DryRun {
		if len(r.Domains) > 0 {
			fmt.Fprintln(w, "Domains:")
			for _, d := range r.Domains {
				fmt.Fprintf(w, "  domain/%s: %d GPU(s), %s\n", d.ID, len(d.GPUs), d.Reason)
			}
		}
		if len(r.Holders) > 0 {
			fmt.Fprintln(w, "Holders:")
			_ = indented(w, func(w io.Writer) error { return printHolders(w, r.Holders, false) })
		}
	}
	verb := strings.ToLower(string(r.Operation))
	target := strings.Join(r.GPUs, ",")
	switch {
	case r.DryRun && r.Succeeded():
		fmt.Fprintf(w, "%s of %s would succeed (dry run)\n", verb, target)
	case r.DryRun:
		fmt.Fprintf(w, "%s of %s would fail (dry run): %s: %s\n", verb, target, r.Failure.Class, r.Failure.Message)
	case r.Succeeded():
		fmt.Fprintf(w, "%s of %s succeeded in %s\n", verb, target, r.FinishedAt.Sub(r.StartedAt).Round(time.Millisecond))
	}
}

func printFailure(w io.Writer, r v1.Report) {
	fmt.Fprintf(w, "error: %s of %s failed in %s: %s: %s\n",
		strings.ToLower(string(r.Operation)), strings.Join(r.GPUs, ","), r.Failure.Phase, r.Failure.Class, r.Failure.Message)
}

// indented runs write into a buffer and writes its lines to w indented by two spaces.
func indented(w io.Writer, write func(io.Writer) error) error {
	var buf bytes.Buffer
	if err := write(&buf); err != nil {
		return err
	}
	for line := range strings.Lines(buf.String()) {
		if _, err := io.WriteString(w, "  "+line); err != nil {
			return err
		}
	}
	return nil
}

func pid(h v1.Holder) string {
	if h.Kernel != "" {
		return "-"
	}
	return strconv.Itoa(h.PID)
}

func devPaths(devs []v1.CharDev) string {
	parts := make([]string, len(devs))
	for i, d := range devs {
		parts[i] = fmt.Sprintf("%s (%d:%d)", d.Path, d.Major, d.Minor)
	}
	return orNone(strings.Join(parts, ", "))
}

func evictedUnits(evs []v1.Eviction) string {
	parts := make([]string, len(evs))
	for i, ev := range evs {
		parts[i] = ev.Unit
	}
	return strings.Join(parts, ",")
}

func orNone(s string) string {
	if s == "" {
		return "<none>"
	}
	return s
}
