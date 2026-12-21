package main

import (
	"flag"
	"fmt"
	"io"

	"github.com/shbhmrzd/agentview/skills"
)

const skillsUsage = `Usage: agentview skills <install|uninstall> --agent <codex|claude>
Manage the optional agentview-verify skill for the current user.
The skill requires agentview on the coding agent's PATH.
Only an exact, unmodified installation can be removed. No agent is started.`

func runSkills(args []string, out, errOut io.Writer) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h" || args[0] == "help") {
		fmt.Fprintln(out, skillsUsage)
		return 0
	}
	if len(args) == 0 || args[0] != "install" && args[0] != "uninstall" {
		fmt.Fprintln(errOut, skillsUsage)
		return 2
	}
	action := args[0]
	flags := flag.NewFlagSet("skills "+action, flag.ContinueOnError)
	flags.SetOutput(errOut)
	flags.Usage = func() { fmt.Fprintln(errOut, skillsUsage) }
	agent := flags.String("agent", "", "codex or claude")
	if err := flags.Parse(args[1:]); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 || *agent != "codex" && *agent != "claude" {
		fmt.Fprintln(errOut, skillsUsage)
		return 2
	}
	var path, message string
	var changed bool
	var err error
	if action == "install" {
		path, changed, err = skills.Install(*agent)
		message = "Already installed"
		if changed {
			message = "Installed"
		}
	} else {
		path, changed, err = skills.Uninstall(*agent)
		message = "Already absent"
		if changed {
			message = "Removed"
		}
	}
	if err != nil {
		fmt.Fprintf(errOut, "Could not %s agentview-verify for %s. %q\n", action, *agent, err.Error())
		return 1
	}
	fmt.Fprintf(out, "%s agentview-verify for %s at %q\n", message, *agent, path)
	if action == "install" {
		invocation := "$agentview-verify"
		if *agent == "claude" {
			invocation = "/agentview-verify"
		}
		fmt.Fprintf(out, "Use %s in the main session. Start a new session if it isn't listed.\n", invocation)
	}
	return 0
}
