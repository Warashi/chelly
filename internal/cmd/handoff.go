/*
Copyright © 2026 Shinnosuke Sawada-Dazai <3600530+Warashi@users.noreply.github.com>

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

	http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/Warashi/chelly/internal/config"
	"github.com/Warashi/chelly/internal/container"
	"github.com/Warashi/chelly/internal/handoff"
	"github.com/Warashi/chelly/internal/progstatus"
	"github.com/spf13/cobra"
)

func newHandoffCommand() *cobra.Command {
	handoffCmd := &cobra.Command{
		Use:   "handoff",
		Short: "Move Git history between your repository and isolated agent clones",
	}

	handoffCmd.AddCommand(
		newHandoffCreateCommand(),
		newHandoffFetchCommand(),
		newHandoffLogCommand(),
		newHandoffArchiveCommand(),
		newHandoffTakeCommand(),
		newHandoffUpdateCommand(),
		newHandoffSendCommand(),
		newHandoffRemoveCommand(),
		newHandoffListCommand(),
		newHandoffWhereCommand(),
		newHandoffIDCommand(),
		newHandoffNameCommand(),
		newHandoffAgentCommand(),
	)

	return handoffCmd
}

// targets selects the repositories a handoff command works on: the current
// directory, every --repo, or with --every-repo each repository that has a
// clone of one of the names.
type targets struct {
	repos []string
	every bool
}

func (t *targets) register(cobraCmd *cobra.Command, every bool) {
	cobraCmd.Flags().StringArrayVar(&t.repos, "repo", nil, "work in this repository instead (repeatable)")

	if every {
		cobraCmd.Flags().BoolVar(&t.every, "every-repo", false,
			"work in every repository that has a clone of the name")
		cobraCmd.MarkFlagsMutuallyExclusive("repo", "every-repo")
	}
}

type target struct {
	dir  string
	name string
}

// resolve pairs repositories with names; an empty name means the default
// of the repository (its checked out branch).
func (t *targets) resolve(cobraCmd *cobra.Command, names []string) ([]target, error) {
	if len(names) == 0 {
		names = []string{""}
	}

	if t.every {
		return everyRepo(cobraCmd, names)
	}

	dirs := t.repos
	if len(dirs) == 0 {
		currentDir, err := os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("getting working directory: %w", err)
		}

		dirs = []string{currentDir}
	}

	var result []target

	for _, dir := range dirs {
		for _, name := range names {
			result = append(result, target{dir: dir, name: name})
		}
	}

	return result, nil
}

func everyRepo(cobraCmd *cobra.Command, names []string) ([]target, error) {
	if slices.Contains(names, "") {
		return nil, errEveryRepoNeedsName
	}

	handoffs, err := newHandoffs(cobraCmd, "", true)
	if err != nil {
		return nil, err
	}

	entries, err := handoffs.List(cobraCmd.Context(), true)
	if err != nil {
		return nil, fmt.Errorf("listing clones: %w", err)
	}

	var result []target

	for _, entry := range entries {
		if entry.Owner != "" && slices.Contains(names, entry.Name) {
			result = append(result, target{dir: entry.Owner, name: entry.Name})
		}
	}

	if len(result) == 0 {
		return nil, fmt.Errorf("%w: %s", errNoClone, strings.Join(names, ", "))
	}

	return result, nil
}

var (
	errEveryRepoNeedsName = errors.New("--every-repo needs NAME")
	errNoClone            = errors.New("no repository has a clone named")
	errSomeFailed         = errors.New("some handoffs failed")
	errTooManyArgs        = errors.New("too many arguments")
)

const ghProgram = "gh"

// runTargets runs op for each target, going on after a failure so that one
// broken clone does not block the rest, and fails if any of them failed.
func runTargets(
	cobraCmd *cobra.Command, list []target, operation func(*handoff.Handoffs, context.Context, string) error,
) error {
	return withStatus(cobraCmd, func(status progstatus.Reporter) error {
		return runTargetsWith(cobraCmd, list, operation, status)
	})
}

func runTargetsWith(
	cobraCmd *cobra.Command, list []target, operation func(*handoff.Handoffs, context.Context, string) error,
	status progstatus.Reporter,
) error {
	// One agent serves every target, so the pre_run commands of the profile run once.
	agent, err := newAgent(cobraCmd)
	if err != nil {
		return err
	}

	if len(list) == 1 {
		handoffs, err := newHandoffs(cobraCmd, list[0].dir, false)
		if err != nil {
			return err
		}

		handoffs.Agent = agent

		return operation(handoffs, cobraCmd.Context(), list[0].name)
	}

	failed := 0

	for index, item := range list {
		cobraCmd.Printf("== %s %s\n", item.dir, item.name)
		status.Progress(
			fmt.Sprintf("%s (%d/%d)", cobraCmd.CommandPath(), index+1, len(list)),
			index*100/len(list),
		)

		handoffs, err := newHandoffs(cobraCmd, item.dir, false)
		if err == nil {
			handoffs.Agent = agent

			err = operation(handoffs, cobraCmd.Context(), item.name)
		}

		if err != nil {
			failed++

			cobraCmd.PrintErrf("chelly: %s %s: %v\n", item.dir, item.name, err)
		}
	}

	if failed > 0 {
		return fmt.Errorf("%w: %d of %d", errSomeFailed, failed, len(list))
	}

	return nil
}

func newHandoffCreateCommand() *cobra.Command {
	var (
		selected targets
		number   int
	)

	createCmd := &cobra.Command{
		Use:          "create [NAME [COMMIT]]",
		Short:        "Clone HEAD, or COMMIT without moving HEAD, into a new agent clone",
		Args:         cobra.MaximumNArgs(2), //nolint:mnd // NAME and COMMIT
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			if cobraCmd.Flags().Changed("pr") {
				return createForPullRequest(cobraCmd, &selected, args, number)
			}

			list, err := selected.resolve(cobraCmd, args[:min(len(args), 1)])
			if err != nil {
				return err
			}

			commit := ""
			if len(args) == 2 { //nolint:mnd // NAME and COMMIT
				commit = args[1]
			}

			return runTargets(cobraCmd, list, func(h *handoff.Handoffs, ctx context.Context, name string) error {
				return h.Create(ctx, name, commit)
			})
		},
	}

	createCmd.Flags().IntVar(&number, "pr", 0, "clone the head of this pull request, named <repo>-pr-<number> by default")
	selected.register(createCmd, false)

	return createCmd
}

// createForPullRequest creates a clone of the head of a pull request of
// one repository; HEAD and the branches stay as they are.
func createForPullRequest(cobraCmd *cobra.Command, selected *targets, args []string, number int) error {
	if len(args) > 1 || number <= 0 {
		return fmt.Errorf("%w: --pr takes a positive number and no COMMIT", errTooManyArgs)
	}

	list, err := selected.resolve(cobraCmd, args)
	if err != nil {
		return err
	}

	if len(list) > 1 {
		return fmt.Errorf("%w: --pr needs a single repository", errTooManyArgs)
	}

	return runTargets(cobraCmd, list, func(handoffs *handoff.Handoffs, ctx context.Context, name string) error {
		head, prName, err := handoffs.FetchPullRequest(ctx, ghProgram, number)
		if err != nil {
			return fmt.Errorf("fetching pull request %d: %w", number, err)
		}

		if name == "" {
			name = prName
		}

		return handoffs.Create(ctx, name, head)
	})
}

func newHandoffFetchCommand() *cobra.Command {
	var selected targets

	fetchCmd := &cobra.Command{
		Use:          "fetch [NAME...]",
		Short:        "Collect the agent's commits and check the paths they add",
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			list, err := selected.resolve(cobraCmd, args)
			if err != nil {
				return err
			}

			return runTargets(cobraCmd, list, (*handoff.Handoffs).Fetch)
		},
	}

	selected.register(fetchCmd, true)

	return fetchCmd
}

func newHandoffLogCommand() *cobra.Command {
	var selected targets

	logCmd := &cobra.Command{
		Use:          "log [--repo DIR... | --every-repo] [NAME [GIT-LOG-ARGS...]]",
		Short:        "Show the fetched commits with git log",
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			names, logArgs := splitLogArgs(cobraCmd, args)

			list, err := selected.resolve(cobraCmd, names)
			if err != nil {
				return err
			}

			// Not runTargets: reading the owner's repository needs no agent,
			// so the pre_run commands of the handoff profile do not run.
			failed := 0

			for _, item := range list {
				if len(list) > 1 {
					cobraCmd.Printf("== %s %s\n", item.dir, item.name)
				}

				if err := logOne(cobraCmd, item, logArgs); err != nil {
					if len(list) == 1 {
						return err
					}

					failed++

					cobraCmd.PrintErrf("chelly: %s %s: %v\n", item.dir, item.name, err)
				}
			}

			if failed > 0 {
				return fmt.Errorf("%w: %d of %d", errSomeFailed, failed, len(list))
			}

			return nil
		},
	}

	// Arguments after NAME belong to git log, flags included.
	logCmd.Flags().SetInterspersed(false)
	selected.register(logCmd, true)

	return logCmd
}

// logOne shows the fetched commits of one repository. git runs on the
// terminal itself so that its pager and colors apply.
func logOne(cobraCmd *cobra.Command, item target, logArgs []string) error {
	handoffs, err := newHandoffs(cobraCmd, item.dir, false)
	if err != nil {
		return err
	}

	commits, err := handoffs.Range(cobraCmd.Context(), item.name)
	if err != nil {
		return fmt.Errorf("finding fetched commits: %w", err)
	}

	//nolint:gosec // git log with the owner's own arguments
	gitLog := exec.CommandContext(cobraCmd.Context(), "git", append([]string{"log", commits}, logArgs...)...)
	gitLog.Dir = handoffs.Dir
	gitLog.Stdin = os.Stdin
	gitLog.Stdout = cobraCmd.OutOrStdout()
	gitLog.Stderr = cobraCmd.ErrOrStderr()

	if err := gitLog.Run(); err != nil {
		return fmt.Errorf("running git log: %w", err)
	}

	return nil
}

// splitLogArgs separates NAME from the git log arguments. Without
// interspersed flags, a -- after NAME reaches args as is and is dropped,
// while one before any argument is consumed by the flag parser.
func splitLogArgs(cobraCmd *cobra.Command, args []string) ([]string, []string) {
	if dash := cobraCmd.ArgsLenAtDash(); dash >= 0 {
		return args[:dash], args[dash:]
	}

	if len(args) == 0 {
		return nil, nil
	}

	logArgs := args[1:]
	if len(logArgs) > 0 && logArgs[0] == "--" {
		logArgs = logArgs[1:]
	}

	return args[:1], logArgs
}

func newHandoffArchiveCommand() *cobra.Command {
	var dir string

	archiveCmd := &cobra.Command{
		Use:          "archive [--repo DIR] NAME [PATH...]",
		Short:        "Write the committed files of the clone's HEAD as a tar to stdout",
		Args:         cobra.MinimumNArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			handoffs, err := newHandoffs(cobraCmd, dir, true)
			if err != nil {
				return err
			}

			return handoffs.Archive(cobraCmd.Context(), args[0], args[1:])
		},
	}

	archiveCmd.Flags().StringVar(&dir, "repo", "", "work in this repository instead")

	return archiveCmd
}

func newHandoffTakeCommand() *cobra.Command {
	var (
		opts     handoff.TakeOptions
		selected targets
	)

	takeCmd := &cobra.Command{
		Use:          "take [NAME [COMMIT...]]",
		Short:        "Cherry-pick the fetched commits onto HEAD and update the clone",
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			list, err := selected.resolve(cobraCmd, args[:min(len(args), 1)])
			if err != nil {
				return err
			}

			if len(args) > 1 {
				if len(list) > 1 {
					return fmt.Errorf("%w: COMMIT needs a single repository", errTooManyArgs)
				}

				opts.Commits = args[1:]
			}

			return runTargets(cobraCmd, list, func(h *handoff.Handoffs, ctx context.Context, name string) error {
				return h.Take(ctx, name, opts)
			})
		},
	}

	takeCmd.Flags().BoolVar(&opts.Force, "force", false, "take commits that did not pass the check of fetch")
	takeCmd.Flags().BoolVar(&opts.NoUpdate, "no-update", false, "leave the clone as it is")
	selected.register(takeCmd, true)

	return takeCmd
}

func newHandoffUpdateCommand() *cobra.Command {
	var selected targets

	updateCmd := &cobra.Command{
		Use:          "update [NAME...]",
		Short:        "Reset the agent clone to the tip of your branch",
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			list, err := selected.resolve(cobraCmd, args)
			if err != nil {
				return err
			}

			return runTargets(cobraCmd, list, (*handoff.Handoffs).Update)
		},
	}

	selected.register(updateCmd, true)

	return updateCmd
}

func newHandoffSendCommand() *cobra.Command {
	var selected targets

	sendCmd := &cobra.Command{
		Use:          "send [NAME [REF...]]",
		Short:        "Deliver your branches to upstream/<branch> in the agent clone",
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			list, err := selected.resolve(cobraCmd, args[:min(len(args), 1)])
			if err != nil {
				return err
			}

			var refs []string

			if len(args) > 1 {
				if len(list) > 1 {
					return fmt.Errorf("%w: REF needs a single repository", errTooManyArgs)
				}

				refs = args[1:]
			}

			return runTargets(cobraCmd, list, func(h *handoff.Handoffs, ctx context.Context, name string) error {
				return h.Send(ctx, name, refs)
			})
		},
	}

	selected.register(sendCmd, true)

	return sendCmd
}

func newHandoffRemoveCommand() *cobra.Command {
	var (
		force    bool
		selected targets
	)

	removeCmd := &cobra.Command{
		Use:          "remove [NAME...]",
		Short:        "Delete agent clones and their remotes",
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			list, err := selected.resolve(cobraCmd, args)
			if err != nil {
				return err
			}

			return runTargets(cobraCmd, list, func(h *handoff.Handoffs, ctx context.Context, name string) error {
				return h.Remove(ctx, name, force)
			})
		},
	}

	removeCmd.Flags().BoolVar(&force, "force", false, "discard uncollected commits and uncommitted changes")
	selected.register(removeCmd, true)

	return removeCmd
}

func newHandoffListCommand() *cobra.Command {
	var all, asJSON bool

	listCmd := &cobra.Command{
		Use:          "list",
		Short:        "List handoffs with their state",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, _ []string) error {
			handoffs, err := newHandoffs(cobraCmd, "", true)
			if err != nil {
				return err
			}

			entries, err := handoffs.List(cobraCmd.Context(), all)
			if err != nil {
				return fmt.Errorf("listing handoffs: %w", err)
			}

			if asJSON {
				return printJSON(cobraCmd.OutOrStdout(), entries)
			}

			return printEntries(cobraCmd.OutOrStdout(), entries)
		},
	}

	listCmd.Flags().BoolVar(&all, "all", false, "list the clones of every repository under the handoff root")
	listCmd.Flags().BoolVar(&asJSON, "json", false, "print a JSON array")

	return listCmd
}

func printJSON(out io.Writer, entries []handoff.Entry) error {
	if entries == nil {
		entries = []handoff.Entry{}
	}

	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(entries); err != nil {
		return fmt.Errorf("writing JSON: %w", err)
	}

	return nil
}

const shortHead = 12

func printEntries(out io.Writer, entries []handoff.Entry) error {
	table := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0) //nolint:mnd // column padding
	_, _ = fmt.Fprintln(table, "REPO\tNAME\tSTATE\tHEAD\tBRANCH")

	for _, entry := range entries {
		_, _ = fmt.Fprintf(table, "%s\t%s\t%s\t%s\t%s\n",
			entry.Repo, entry.Name, entry.State, entry.Head[:min(len(entry.Head), shortHead)], entry.Branch)
	}

	if err := table.Flush(); err != nil {
		return fmt.Errorf("writing table: %w", err)
	}

	return nil
}

func newHandoffWhereCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "where",
		Short:        "Print the directory holding this repository's agent clones",
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, _ []string) error {
			handoffs, err := newHandoffs(cobraCmd, "", false)
			if err != nil {
				return err
			}

			return handoffs.Where(cobraCmd.Context())
		},
	}
}

func newHandoffIDCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "id NAME",
		Short:        "Print the ID of a handoff name",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			id, err := handoff.ID(args[0])
			if err != nil {
				return fmt.Errorf("resolving id: %w", err)
			}

			cobraCmd.Println(id)

			return nil
		},
	}
}

func newHandoffNameCommand() *cobra.Command {
	return &cobra.Command{
		Use:          "name ID",
		Short:        "Print the handoff name of an ID",
		Args:         cobra.ExactArgs(1),
		SilenceUsage: true,
		RunE: func(cobraCmd *cobra.Command, args []string) error {
			name, err := handoff.Name(args[0])
			if err != nil {
				return fmt.Errorf("resolving name: %w", err)
			}

			cobraCmd.Println(name)

			return nil
		},
	}
}

// newHandoffs prepares handoff operations for the repository in dir, or in
// the current directory when dir is empty. withAgent also checks the image and run configuration, which
// operations that only read the owner's repository do not need.
func newHandoffs(cobraCmd *cobra.Command, dir string, withAgent bool) (*handoff.Handoffs, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}

	if dir == "" {
		dir, err = os.Getwd()
		if err != nil {
			return nil, fmt.Errorf("getting working directory: %w", err)
		}
	}

	handoffs := &handoff.Handoffs{
		Root:  cfg.HandoffRoot,
		Dir:   dir,
		Agent: nil,
		Out:   cobraCmd.OutOrStdout(),
		Err:   cobraCmd.ErrOrStderr(),
	}

	if !withAgent {
		return handoffs, nil
	}

	agent, err := newContainerAgent(cobraCmd.Context(), cfg, cobraCmd.ErrOrStderr())
	if err != nil {
		return nil, err
	}

	handoffs.Agent = agent

	return handoffs, nil
}

// newAgent returns the agent of the configuration, running the pre_run
// commands of the handoff profile.
func newAgent(cobraCmd *cobra.Command) (containerAgent, error) {
	cfg, err := config.LoadConfig()
	if err != nil {
		return containerAgent{}, fmt.Errorf("loading config: %w", err)
	}

	return newContainerAgent(cobraCmd.Context(), cfg, cobraCmd.ErrOrStderr())
}

// ownerOnlyEnv must not reach the agent side: the owner's SSH agent would let
// the agent authenticate as the owner, and agent commits must keep the
// identity configured in the image.
var ownerOnlyEnv = []string{
	"SSH_AUTH_SOCK", "SSH_AGENT_PID",
	"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL", "GIT_COMMITTER_NAME", "GIT_COMMITTER_EMAIL",
}

// containerAgent runs handoff scripts in the chelly container with the
// handoff volume mounted at the handoff root and as the working directory,
// the way chelly run would start a container, but as a child process with
// stdin and stdout connected to the caller's pipes and never a terminal.
type containerAgent struct {
	cfg       config.Config
	extraArgs []string
	envFiles  []string
	mountArgs []string
	// shared names a running container that scripts run in with exec, set
	// up by whoever started it; empty starts a container for each script.
	shared string
	stderr io.Writer
}

func newContainerAgent(ctx context.Context, cfg config.Config, stderr io.Writer) (containerAgent, error) {
	if shared := os.Getenv(sharedAgentEnv); shared != "" {
		return containerAgent{cfg: cfg, extraArgs: nil, envFiles: nil, mountArgs: nil, shared: shared, stderr: stderr}, nil
	}

	extraArgs, err := validateRunConfig(cfg)
	if err != nil {
		return containerAgent{}, err
	}

	mountArgs, err := container.VolumeMountArgs(cfg.ContainerCmd, []container.VolumeMount{
		{Volume: cfg.HandoffVolume, Subpath: "", Target: cfg.HandoffRoot},
	})
	if err != nil {
		return containerAgent{}, fmt.Errorf("mounting the handoff volume: %w", err)
	}

	currentDir, err := os.Getwd()
	if err != nil {
		return containerAgent{}, fmt.Errorf("getting working directory: %w", err)
	}

	profile, err := profileOf(cfg, config.HandoffProfile, false)
	if err != nil {
		return containerAgent{}, err
	}

	if err := container.CheckImage(ctx, cfg.ContainerCmd); err != nil {
		return containerAgent{}, fmt.Errorf("checking image: %w", err)
	}

	hookEnv := hookMounts{binds: cfg.AdditionalMounts, clones: nil, volume: cfg.HandoffVolume}
	if err := runHooks(ctx, profile.PreRun, currentDir, config.HandoffProfile, hookEnv, stderr); err != nil {
		return containerAgent{}, err
	}

	envFiles, skipped, err := config.ResolveEnvFiles(cfg.EnvFiles, currentDir)
	if err != nil {
		return containerAgent{}, fmt.Errorf("resolving env_files: %w", err)
	}

	for _, entry := range skipped {
		_, _ = fmt.Fprintf(stderr, "chelly: warning: env file %q not found, skipping\n", entry)
	}

	return containerAgent{
		cfg: cfg, extraArgs: append(extraArgs, profile.RunArgs...), envFiles: envFiles, mountArgs: mountArgs,
		shared: "", stderr: stderr,
	}, nil
}

func (a containerAgent) Run(
	ctx context.Context, script string, args []string, stdin io.Reader, stdout io.Writer,
) error {
	root := a.cfg.HandoffRoot

	userArgs := append([]string{"bash", "-euc", script, "bash"}, args...)

	runArgs := a.runArgs(userArgs)
	if a.shared != "" {
		runArgs = container.ExecArgs(a.shared, root, userArgs)
	}

	cmd := exec.CommandContext(ctx, a.cfg.ContainerCmd, runArgs...) //nolint:gosec // configured runtime
	cmd.Env = withoutOwnerOnly(os.Environ(), func(entry string) string {
		name, _, _ := strings.Cut(entry, "=")

		return name
	})
	cmd.Stdin = stdin
	cmd.Stdout = stdout
	cmd.Stderr = a.stderr

	if err := cmd.Run(); err != nil {
		return fmt.Errorf("running container: %w", err)
	}

	return nil
}

// runArgs starts a container with the handoff root as the current
// directory; nothing of the host's current directory is mounted.
func (a containerAgent) runArgs(userArgs []string) []string {
	return container.RunArgs(container.RunConfig{
		ContainerCmd:     a.cfg.ContainerCmd,
		Workdir:          a.cfg.HandoffRoot,
		Init:             a.cfg.Init,
		AdditionalMounts: a.cfg.AdditionalMounts,
		MountArgs:        a.mountArgs,
		InheritEnv:       withoutOwnerOnly(a.cfg.InheritEnv, func(name string) string { return name }),
		EnvFiles:         a.envFiles,
		ExtraArgs:        a.extraArgs,
	}, "", false, userArgs)
}

func withoutOwnerOnly(entries []string, name func(string) string) []string {
	return slices.DeleteFunc(slices.Clone(entries), func(entry string) bool {
		return slices.Contains(ownerOnlyEnv, name(entry))
	})
}
