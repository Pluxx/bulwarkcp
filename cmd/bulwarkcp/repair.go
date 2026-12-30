package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"bulwarkcp/internal/agent/ops"
	"bulwarkcp/internal/jobs"
)

const repairTimeout = 30 * time.Minute

// repair works without the worker, which may be what is broken.
func repair(ctx context.Context, p *panel, args []string) error {
	f := flag.NewFlagSet("repair", flag.ContinueOnError)
	fix := f.Bool("fix", false, "put right what differs; changes made by hand to files of the panel are lost")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", f.Arg(0))
	}
	action := "check"
	if *fix {
		action = "fix"
	}
	if err := p.audit(ctx, "repair", action); err != nil {
		return err
	}
	say := func(format string, args ...any) { fmt.Println("  " + oneLine(fmt.Sprintf(format, args...))) }
	ctx = ops.WithLog(ops.WithActor(ctx, commandLine), func(line string) { say("%s", line) })
	report, err := jobs.Repair(ctx, p.deps(), *fix, say, printFindings)
	if err != nil || !*fix {
		return err
	}
	if len(report.Findings) > 0 {
		fmt.Println("\nAfterwards:")
		printFindings(report)
	}
	if report.Left() > 0 {
		return errors.New("not everything could be put right; see the list")
	}
	return nil
}

func printFindings(p jobs.RepairReport) {
	for _, f := range p.Findings {
		fmt.Printf("%-8s %s\n", oneLine(f.State), oneLine(f))
	}
	fmt.Println(plain(p))
}
