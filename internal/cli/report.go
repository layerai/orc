package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/layerai/orc/internal/engine"
	"github.com/layerai/orc/internal/feed"
	"github.com/layerai/orc/internal/metrics"
	"github.com/layerai/orc/internal/plan"
	orcreport "github.com/layerai/orc/internal/report"
	"github.com/layerai/orc/internal/storage"
)

func newReportCmd() *cobra.Command {
	var format, output, since, planFile, addr string
	var serve bool
	var maxInline int64

	cmd := &cobra.Command{
		Use:   "report [dir]",
		Short: "Write a report of the project: its plan, graph, state, last build, lint, tests, publishing and outputs",
		Long: "report writes where a project stands, without building, judging or publishing anything. " +
			"The html format is one self-contained page that previews the outputs; csv has a row per node; " +
			"json has the whole model. The format follows the output file's extension unless --format names one.",
		Example: "  orc report -o report.html\n  orc report -o report/\n  orc report --serve\n  orc report --plan plan.json -o report.html\n  orc report --format csv > nodes.csv",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := projectDir(args)
			toDir := isDirOutput(output)
			if format == "" && !toDir {
				format = orcreport.FormatOf(output)
			}
			if format == "" {
				format = "html"
			}
			if (toDir || serve) && !strings.EqualFold(format, "html") {
				return fmt.Errorf("a report to a directory or served is html, not %s", format)
			}

			r, err := orcreport.New(format, orcreport.Settings{MaxInline: maxInline})
			if err != nil {
				return err
			}

			from, err := parseSince(since, time.Now())
			if err != nil {
				return err
			}

			var saved *plan.Saved
			if planFile != "" {
				if saved, err = readPlan(planFile); err != nil {
					return err
				}
			}

			gather := func(ctx context.Context, w *engine.Workspace) (*orcreport.Report, error) {
				// The storage plugin is loaded only for a project with
				// metrics.
				var store metrics.Store
				var err error
				if len(w.State.Metrics) > 0 || len(w.State.MetricsImports) > 0 {
					if store, err = metricsStore(cmd, w); err != nil {
						return nil, err
					}
				}

				opts := orcreport.Options{OrcVersion: version(), MetricsSince: from, Metrics: store, SavedPlan: saved}
				if opts.PluginsSHA256, err = pluginsSHA256(w.Lock); err != nil {
					return nil, err
				}

				return orcreport.Gather(ctx, w, opts)
			}

			if serve {
				return serveReport(cmd, dir, addr, gather)
			}

			// A report only reads: feeds with no snapshot are fetched to
			// build the graph, but nothing is pinned.
			w, err := openFeeds(cmd, dir, feed.Missing, false, cmd.ErrOrStderr(), false)
			if err != nil {
				return err
			}
			model, err := gather(cmd.Context(), w)
			if err != nil {
				return err
			}

			if toDir {
				if err := orcreport.WriteDir(output, model); err != nil {
					return err
				}
				fmt.Fprintf(cmd.ErrOrStderr(), "Wrote the report to %s; open %s.\n", output, filepath.Join(output, "index.html"))
				return nil
			}

			var buf bytes.Buffer
			if err := r.Write(&buf, model); err != nil {
				return err
			}

			if format == "html" && buf.Len() > largeReport {
				fmt.Fprintf(cmd.ErrOrStderr(), "warning: the report is %d MB; orc report -o <dir>/ writes the outputs beside the page instead of in it.\n", buf.Len()>>20)
			}

			if output == "" || output == "-" {
				_, err := cmd.OutOrStdout().Write(buf.Bytes())
				return err
			}
			if err := os.WriteFile(output, buf.Bytes(), 0o644); err != nil {
				return err
			}
			fmt.Fprintf(cmd.ErrOrStderr(), "Wrote the %s report to %s.\n", strings.ToLower(format), output)

			return nil
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "", "file to write, or - for standard output (the default); a directory, ending in /, gets index.html with every file beside it")
	cmd.Flags().BoolVar(&serve, "serve", false, "serve the report on this machine, streaming files from the project's storage, and reload it as the project changes")
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:0", "with --serve, the loopback address to listen on; port 0 picks a free one")
	cmd.Flags().StringVarP(&format, "format", "f", "", "report format: "+strings.Join(orcreport.Formats(), ", "))
	cmd.Flags().StringVar(&since, "since", "7d", "where the period metrics are reported over starts: a date, such as 2026-12-01, or a number of days back, such as 30d")
	cmd.Flags().StringVar(&planFile, "plan", "", "a plan orc plan --out saved: the report says whether orc build --plan would still build exactly it, and what changed if not")
	cmd.Flags().Int64Var(&maxInline, "max-inline", orcreport.DefaultMaxInline, "largest output in bytes the html report embeds; larger ones link to the local store, and a negative value embeds none")

	return cmd
}

// isDirOutput reports whether -o names a directory: it ends in a slash, or
// is one already.
func isDirOutput(output string) bool {
	if output == "" || output == "-" {
		return false
	}
	if strings.HasSuffix(output, "/") || strings.HasSuffix(output, string(filepath.Separator)) {
		return true
	}
	info, err := os.Stat(output)

	return err == nil && info.IsDir()
}

// serveReport serves the report on the loopback interface until the
// command is interrupted. Each time the project or its state changes, the
// page reloads and the report is gathered again.
func serveReport(cmd *cobra.Command, dir, addr string, gather func(context.Context, *engine.Workspace) (*orcreport.Report, error)) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("--addr %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("--addr %q: the report is served on the loopback interface only, such as 127.0.0.1:8484", addr)
	}

	// The server opens the project on its own each time, without the
	// command's tracking, and says what is wrong with it only when that
	// changes.
	var mu sync.Mutex
	var lastDiags string
	open := func(ctx context.Context) (*engine.Workspace, error) {
		w, diags := engine.Open(ctx, dir, engine.Options{Feeds: feed.Options{Mode: feed.Missing}, FeedPlugin: feedPlugin(cmd)})
		var buf bytes.Buffer
		printDiags(&buf, diags)
		mu.Lock()
		if buf.String() != lastDiags {
			lastDiags = buf.String()
			_, _ = cmd.ErrOrStderr().Write(buf.Bytes())
		}
		mu.Unlock()
		if w == nil {
			return nil, errFailed
		}
		w.Storage = projectStorage(cmd, w.Project, w.Lock, w.State)

		return w, nil
	}

	srv := &orcreport.Server{
		Version: func(ctx context.Context) (string, error) {
			w, err := open(ctx)
			if err != nil {
				return "", err
			}
			return standing(w), nil
		},
		Load: func(ctx context.Context) (*orcreport.Report, storage.Storage, error) {
			w, err := open(ctx)
			if err != nil {
				return nil, nil, err
			}
			r, err := gather(ctx, w)
			return r, w.Storage, err
		},
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-cmd.Context().Done()
		_ = hs.Close()
	}()

	fmt.Fprintf(cmd.ErrOrStderr(), "Serving the report at http://%s/ until interrupted (Ctrl-C).\n", ln.Addr())
	if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

// standing is a fingerprint of where a project stands: the state's stored
// version and every node's hash. It changes when the report would.
func standing(w *engine.Workspace) string {
	h := sha256.New()
	_, _ = io.WriteString(h, w.State.StoredVersion())
	for _, id := range w.Graph.Order {
		_, _ = io.WriteString(h, "\x00"+id+"\x00"+w.Graph.Nodes[id].Hash)
	}

	return hex.EncodeToString(h.Sum(nil))[:16]
}

// largeReport is the size of a one-file report past which orc suggests
// embedding less.
const largeReport = 50 << 20

// parseSince reads --since: a date, which starts at midnight UTC, or a
// number of days back from now, 30d.
func parseSince(value string, now time.Time) (time.Time, error) {
	if days, ok := strings.CutSuffix(value, "d"); ok {
		if n, err := strconv.Atoi(days); err == nil && n >= 0 {
			return now.AddDate(0, 0, -n), nil
		}
	}
	if t, err := time.Parse(time.DateOnly, value); err == nil {
		return t, nil
	}

	return time.Time{}, fmt.Errorf("--since %q must be a date, such as 2026-12-01, or a number of days, such as 30d", value)
}
