package main

import (
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"strings"

	"golang.org/x/term"
)

const (
	repoDocsURL   = "https://github.com/b92c/gowatch#readme"
	repoIssuesURL = "https://github.com/b92c/gowatch/issues"
)

var bannerLines = []string{
	" ██████╗  ██████╗ ██╗    ██╗ █████╗ ████████╗ ██████╗██╗  ██╗",
	"██╔════╝ ██╔═══██╗██║    ██║██╔══██╗╚══██╔══╝██╔════╝██║  ██║",
	"██║  ███╗██║   ██║██║ █╗ ██║███████║   ██║   ██║     ███████║",
	"██║   ██║██║   ██║██║███╗██║██╔══██║   ██║   ██║     ██╔══██║",
	"╚██████╔╝╚██████╔╝╚███╔███╔╝██║  ██║   ██║   ╚██████╗██║  ██║",
	" ╚═════╝  ╚═════╝  ╚══╝╚══╝ ╚═╝  ╚═╝   ╚═╝    ╚═════╝╚═╝  ╚═╝",
}

var bannerGradient = []string{"1;96", "1;96", "1;36", "1;36", "1;94", "1;94"}

func supportsColor(w io.Writer) bool {
	if os.Getenv("NO_COLOR") != "" || strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	if v := os.Getenv("FORCE_COLOR"); v != "" && v != "0" {
		return true
	}
	if v := os.Getenv("CLICOLOR_FORCE"); v != "" && v != "0" {
		return true
	}
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	fd := f.Fd()
	if fd > math.MaxInt {
		return false
	}
	return term.IsTerminal(int(fd)) // #nosec G115 -- fd is bounded by math.MaxInt above
}

func writeUsage(w io.Writer, fs *flag.FlagSet) {
	renderUsage(w, fs, supportsColor(w))
}

func renderUsage(w io.Writer, fs *flag.FlagSet, useColor bool) {
	paint := func(code, text string) string {
		if !useColor {
			return text
		}
		return "\x1b[" + code + "m" + text + "\x1b[0m"
	}

	_, _ = fmt.Fprintln(w)
	for i, line := range bannerLines {
		code := bannerGradient[i%len(bannerGradient)]
		_, _ = fmt.Fprintln(w, paint(code, line))
	}
	_, _ = fmt.Fprintf(w, "  %s\n\n", paint("2", "Real-time Docker, Multi-Host SSH & AWS Terminal Observability"))

	_, _ = fmt.Fprintln(w, paint("1;97", "USAGE"))
	_, _ = fmt.Fprintf(w, "  %s %s\n", paint("1;36", "gowatch"), paint("2", "[flags]"))
	_, _ = fmt.Fprintf(w, "  %s %s %s\n\n", paint("1;36", "gowatch"), paint("1;32", "mcp"), paint("2", "[flags]"))

	_, _ = fmt.Fprintln(w, paint("1;97", "COMMANDS"))
	_, _ = fmt.Fprintf(w, "  %s   %s\n\n", paint("1;32", "mcp"), "Start the Model Context Protocol (MCP) server (stdio or http)")

	_, _ = fmt.Fprintln(w, paint("1;97", "FLAGS"))
	type flagRow struct {
		name  string
		typ   string
		usage string
	}
	var rows []flagRow
	maxWidth := 0
	fs.VisitAll(func(f *flag.Flag) {
		typ, usage := flag.UnquoteUsage(f)
		row := flagRow{
			name:  "--" + f.Name,
			typ:   typ,
			usage: usage,
		}
		width := len(row.name)
		if row.typ != "" {
			width += len(row.typ) + 3 // " <type>"
		}
		if width > maxWidth {
			maxWidth = width
		}
		rows = append(rows, row)
	})
	for _, row := range rows {
		rawLen := len(row.name)
		sig := paint("1;32", row.name)
		if row.typ != "" {
			rawLen += len(row.typ) + 3
			sig += " " + paint("33", "<"+row.typ+">")
		}
		pad := strings.Repeat(" ", maxWidth-rawLen+2)
		_, _ = fmt.Fprintf(w, "  %s%s%s\n", sig, pad, row.usage)
	}
	_, _ = fmt.Fprintln(w)

	_, _ = fmt.Fprintln(w, paint("1;97", "EXAMPLES"))
	examples := []struct {
		cmd  string
		desc string
	}{
		{"gowatch", "Start the live dashboard"},
		{"gowatch --theme dark", "Start with the Dark color theme"},
		{"gowatch --config ~/.gowatch/config.yaml", "Use a specific config file"},
		{"gowatch --print-default-config", "Print a commented config template"},
		{"gowatch mcp", "Start the MCP server (stdio transport)"},
	}
	maxCmd := 0
	for _, ex := range examples {
		if len(ex.cmd) > maxCmd {
			maxCmd = len(ex.cmd)
		}
	}
	for _, ex := range examples {
		pad := strings.Repeat(" ", maxCmd-len(ex.cmd)+2)
		_, _ = fmt.Fprintf(w, "  %s%s%s\n", paint("36", ex.cmd), pad, paint("2", ex.desc))
	}
	_, _ = fmt.Fprintln(w)

	_, _ = fmt.Fprintln(w, paint("1;97", "DOCS & SUPPORT"))
	_, _ = fmt.Fprintf(w, "  %-15s%s\n", "README & Docs", paint("4;94", repoDocsURL))
	_, _ = fmt.Fprintf(w, "  %-15s%s\n\n", "Issues & Help", paint("4;94", repoIssuesURL))
}
