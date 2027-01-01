package main

import (
	"fmt"
	"io"
	"strings"
)

type helpTopic struct {
	syntax, summary, detail string
}

const (
	summaries     = "Use -s or --short for a compact list, --shortstat for just the totals."
	submitOptions = `Choose one source. Put FILE or @TEMPLATE before any multi-value flags.
For a script, pass exactly one non-blank argument after --, for example
  gdac submit --ram 1GiB -- 'pwd > outputs/where.txt'
  gdac check @train --gpu-cards top bottom --prefer-node-id desk
  gdac submit train.toml --ram 32GiB --vram 12GiB --gpu-count 2
Scripts run via /bin/sh -c in the job's working directory on the node.
The submitting shell's files and environment stay local. Write results to
outputs/ or use "$GDAC_OUTPUTS" after cd.
Only scripts get an automatic name. Use --name to set it.
For retries, set --request-id ID before submit and reuse the same command.
Inline scripts are hidden in submit receipts but stored with the job.

Resource overrides
  --ram SIZE                    Host RAM, required (e.g. 1GiB)
  --node-id ID                  --prefer-node-id ID
  --node-labels LABEL ...       --prefer-node-labels LABEL ...
  --vram SIZE                   Per GPU. Defaults to one card if set.
  --gpu-count N|all             Positive N or all, replaces named cards
  --gpu-cards NAME ...          Registered card names, replaces count
  --gpu-vendor VENDOR           --prefer-gpu-vendor VENDOR
  --gpu-model MODEL             --prefer-gpu-model MODEL
  --gpu-labels LABEL ...        --prefer-gpu-labels LABEL ...
  --gpu-same-model[=false]      Require matching GPU models or clear it
  --gpu-same-as JOB|self        Use the exact node and GPUs of the first start
Use self to keep the first placement across resumes. Jobs may overlap
after the referenced job starts. Add --require JOB:success to wait for
success. Set your own --vram. Omit count to follow the full set.
Omit GPU options for CPU only. GPU preferences require a GPU request.
Choose at most one of --gpu-count and --gpu-cards.
Separate labels and card names with spaces. Repeated groups combine
and replace the corresponding list in the file or template.

` + "Options: --name NAME, --description TEXT, --auto-transfer,\n--publish NAME@VERSION=SUBDIR (repeatable),\n--require JOB[:start|closed|success],\n--when JOB:running, --exclusive or --exclusive-node.\nInputs accept exact versions, comparisons and whole-field patterns such as\n1.*.0-alpha.* (one field per *). Stable selectors skip prereleases.\nPrerelease comparisons opt in only their own base version. Publication\nrequires an exact version. Build metadata (+build) is unsupported."
	nodeDir = "Use --dir NODE_DIR or GDAC_NODE_DIR to select a local node explicitly."
)

// Top-level help, command help and the dashboard all use the same entries.
// Keep each command on its own line so it can be found with a simple search.
var helpGroups = []struct {
	title  string
	topics []helpTopic
}{
	{"Local setup", []helpTopic{
		{"runtime COMMAND", "Check or configure a local execution environment", "Use gdac runtime check --all on an execution node."},
		{"init [--dir ROOT] [--id NODE] [--my-host HOST] [--port PORT]", "Create a private network", "Choose a reachable hostname or IP with --my-host for a network (default 127.0.0.1).\nUse --role compute (default) or voter. Use --virtual 16GiB for a simulated GPU,\n--topology FILE for multiple nodes, or --join to prepare for enrollment only."},
		{"start [--dir NODE_DIR]", "Start the local gdacd in the background", nodeDir + "\nThe log is written to daemon.log in that directory.\nFor foreground use, run gdacd --dir NODE_DIR."},
		{"stop [--dir NODE_DIR]", "Stop the local gdacd without cancelling jobs", nodeDir},
		{"help [COMMAND [ACTION]]", "Show all commands or help for one command", "Examples: gdac help start, gdac status --help"},
	}},
	{"Jobs and scheduling", []helpTopic{
		{"tui [--overview]", "Open the dashboard", "Use H or Shift+Tab for the previous tab and L or Tab for the next.\nPress : for commands and Tab to complete a command. In Jobs, press f to filter, a for all jobs and / to search.\nPress l in Jobs or Nodes for details. J/K select a field and Space expands or folds it.\nUse u/d or PgUp/PgDn to read long values. Press v for JSON or h to close details.\nUse --overview to start on the resource page."},
		{"status [JOB | --short | --shortstat]", "Summarize the fleet and the last 24 hours", "Use --short for a compact overview or --shortstat for one line.\nUse gdac jobs and gdac nodes for lists. gdac status JOB is an alias for gdac job JOB."},
		{"jobs [options]", "List open jobs or filter past results", summaries + "\nScope: --open (default), --closed or -a / --all.\nFilters: --node NODE, --state STATE, --since 24h (or 7d).\nUse --search TEXT to match an ID, name or description, ignoring case.\nStates: " + strings.Join(openStates, ", ") + ", " + strings.Join(closedStates, ", ") + ".\nA terminal state or --since selects closed jobs. --since uses closure time.\nUse --sort closed for recent results, or --all --sort closed to include open jobs.\nOrder: --sort priority|submitted|closed, --order asc|desc, -n COUNT.\nExample: gdac jobs --state failed --since 24h"},
		{"job JOB", "Inspect one job, including closed jobs", "Use the ID for a closed job. With --json, read state for current status and attempts for execution history."},
		{"new [FILE | @TEMPLATE | --from JOB]", "Edit and preview a job before submitting", "Editor order: GDAC_EDITOR, VISUAL, EDITOR, vi\nCopying a job with --from requires Operator access."},
		{"check [options] (FILE | @TEMPLATE | -- 'SCRIPT')", "Check a job without submitting it", submitOptions + "\nCheck confirmed online nodes at idle capacity. Prefer local inputs.\nWith --auto-transfer or auto_transfer=true, check possible sources too.\nNo files are copied, environments prepared or resources reserved.\nExit 0 for a match, 1 for no match, 2 for invalid or inconclusive checks.\nUse --details for JSON with results, reason codes and per-input sources.\nFor current contention, see gdac job JOB or gdac plan --live."},
		{"submit [options] (FILE | @TEMPLATE | -- 'SCRIPT')", "Submit a job from a file, template or script", submitOptions},
		{"logs JOB [COMMAND_ID]", "Read output from a job command (Operator or higher)", "Raw output from the latest main command by default. Does not support --json."},
		{"fetch JOB NEW_DIR", "Compatibility alias for job export JOB NEW_DIR", "Use gdac --json fetch JOB NEW_DIR for a job_id and directory receipt."},
		{"plan [--json] <snapshot.json | - | --live>", "Simulate one scheduling round", "Read the network with --live, a file, or stdin with -. No jobs will run."},
		{"snapshot", "Export the scheduler input as JSON", "Example: gdac snapshot > snapshot.json"},
	}},
	{"Job control", []helpTopic{
		{"describe JOB [TEXT]", "Edit an open job's description", "Viewers can read and search descriptions. Editing requires Operator access.\nOmit TEXT to open the local editor, then review and save the description.\nUse an empty string to clear it. UTF-8 text may span lines (4096 bytes maximum).\nExample: gdac describe train \"Baseline, seed 17\""},
		{"rename JOB NAME", "Rename an open job", "Job names should be unique among open jobs."},
		{"priority JOB VALUE", "Change a job's priority", "VALUE is an integer, min or max. Higher values rank earlier."},
		{"can-preempt JOB true|false", "Allow a job to interrupt lower-priority jobs", ""},
		{"preemptible JOB true|false", "Allow higher-priority jobs to interrupt this job", "The job needs interrupt and resume commands to yield resources."},
		{"pause JOB", "Pause a job until resumed", ""},
		{"resume JOB", "Return a paused job to the queue", ""},
		{"retry JOB", "Retry rejected preparations", ""},
		{"cancel JOB", "Request cancellation", "A suspended job may need to resume on the original device first."},
		{"retry-cancel JOB", "Retry a failed cancellation", "The original command must still be running."},
		{"kill JOB", "Force a running job to stop", ""},
	}},
	{"Nodes and management", []helpTopic{
		{"nodes [--role ROLE] [--presence STATE] [--readiness STATE] [--short | --shortstat]", "List nodes with live availability and resources", summaries + "\nRoles: compute, worker, voter, entry.\n--presence online|unconfirmed|offline checks communication across all roles.\n--readiness ready|unavailable checks registered execution nodes. Ready can include busy GPUs.\nExample: gdac nodes --presence online --readiness unavailable\nAlternatively, --state matches the compact state in -s: offline, unconfirmed,\nready, unavailable, or online for nodes without a compute role."},
		{"node COMMAND", "Inspect a node or change compute and storage settings", "If the node ID is also a setting, separate it with --. Example: gdac node sharing -- labels on."},
		{"network COMMAND", "Manage membership, access and enrollment", ""},
		{"package COMMAND", "Manage packages, replicas and transfers", ""},
		{"template COMMAND", "Manage local job templates", ""},
	}},
}

var subcommands = map[string][]helpTopic{
	"runtime": {
		{"check NAME|--all [--dir NODE_DIR] [--json]", "Refresh local runtime availability", nodeDir + "\nChoose native, venv or docker. Use --all to probe all three.\nRunning nodes refresh their advertised status. Offline checks use the current account.\nA completed check exits successfully even if a runtime is unavailable. Inspect runtimes.NAME.status.\nExample: gdac runtime check --all"},
		{"setup NAME [--dir NODE_DIR] [--json]", "Check whether a built-in runtime needs setup", nodeDir + "\nNative, venv and Docker are already configured. This operation changes nothing.\nUse gdac runtime check native for availability. See gdac help node allow-unsandboxed."},
	},
	"node": {
		{"inspect NODE", "Inspect devices, runtimes, jobs and settings", ""},
		{"allow-unsandboxed on|off [--dir NODE_DIR]", "Allow Unix execution on a trusted local node", nodeDir + "\nOff by default. Run locally as root with gdacd stopped. A remote Admin cannot grant this.\nNative and venv still prefer Bubblewrap. Unix jobs can access files allowed by their UID and groups.\nReserve UID/GID pairs 45000-49095 and read group 44999. Protect credentials and linked files.\nJobs must honor GPU assignments. Only enable this for trusted code and users.\nExample: gdac node allow-unsandboxed on --dir /srv/gdac/nodes/lab"},
		{"sharing NODE on|off", "Allow concurrent jobs", ""},
		{"backfill NODE on|off", "Allow smaller jobs to use spare capacity", ""},
		{"auto-transfer NODE on|off", "Allow incoming automatic transfers", ""},
		{"labels NODE LIST", "Replace node labels", "Use a comma-separated list, or an empty string to clear the labels."},
		{"max-cpu-only-jobs NODE COUNT", "Limit CPU-only jobs (default 1, 0 disables)", ""},
		{"max-parallel-preparations NODE COUNT", "Limit concurrent preparations (default 1)", ""},
		{"preparation-lookahead NODE COUNT", "Limit additional queued jobs to prepare (default 1)", ""},
		{"auto-gc NODE on|off", "Clean up eligible job environments automatically (default on)", ""},
		{"instance-retention NODE DURATION", "Retain eligible environments before auto-GC (default 7d)", ""},
		{"storage NODE", "Inspect managed storage and available space", "gdac [--json] [--via VOTER] node storage NODE\nOperator access required. Uses the same target routing as node roots list.\nCounts regular file lengths in packages and work once per inode. Excludes external links, inbox, manifests and control data. Available is the smaller of filesystem free space and the remaining soft budget.\nExample: gdac --json node storage rent"},
		{"storage-limit NODE SIZE|unlimited", "Set the soft limit for incoming package data", "Operator access required on the network. Applies to an online Compute, Voter, Worker or Entry. Default: unlimited. Use positive integer bytes or KiB, MiB, GiB, TiB.\nChecks new import and transfer data at the destination. Jobs, outputs and environment creation may exceed this limit. No automatic deletion or interruption.\nExamples: gdac node storage-limit rent 200GiB\n          gdac node storage-limit rent unlimited"},
		{"roots list | add PATH | remove PATH [--force]", "Query or edit Package Roots", "gdac [--json] [--via VOTER] node roots list [--node NODE]\n" + replicaTarget + "\nRequires Operator access. Run edits locally, outside the TUI.\ngdac node roots add PATH [--dir NODE_DIR]\ngdac node roots remove PATH [--force] [--dir NODE_DIR]\nChanges apply immediately. Removal requires a reachable voter and an online node.\nUse --force to revoke access without deleting links or files.\nAfter restoring access, run gdac package verify for affected links.\nExample: gdac --via desk node roots list --node rent\nOn rent: gdac node roots add /mnt/data"},
		{"gc NODE [--dry-run | --apply | --pin ID | --unpin ID]", "Preview or apply cleanup of unused environment instances", "Select a voting host or an online worker."},
	},
	"network": {
		{"list [--short | --shortstat]", "List members, roles, access and endpoints", summaries},
		{"create [options]", "Create a private network", "See gdac help init for all options."},
		{"invite [--dir ROOT] --id NODE [--out FILE] [options]", "Create a private invitation (Admin only)", "Defaults to NODE.invite. The joining device supplies its host at redemption.\nKeep the signing voter available until redemption. Options: --port PORT, --ttl 30m, --virtual 16GiB,\n--role entry (default), worker, voter or compute. --entry-only selects entry.\n--access none (default), viewer, operator or admin.\nConfirm trusted voters interactively or with --trust-voter.\nFor compute and voter invitations, the TUI requires --trust-voter and a separate trust confirmation.\nIf delivery fails, retry with the same client and options before expiry.\nUse a new output path if necessary."},
		{"join [--dir ROOT] INVITATION [--my-host HOST] [--try-connect HOST]", "Join a network using an invitation file", "Set --my-host to a reachable hostname or IP unless already configured.\n--try-connect tries that host first, keeping the invited voter identities and ports.\nRun gdac start after enrollment."},
		{"leave [--dir NODE_DIR]", "Retire the local node", nodeDir},
		{"forget NODE [--yes]", "Abandon an offline member and its unresolved jobs (Admin only)", "Irreversible. Old processes may keep running. Unresolved jobs fail with node_forgotten,\nclosed dependencies may run and replica records are discarded. No files are erased.\nRequires a voting majority and an expired registration. Type forget or use --yes."},
		{"remove NODE", "Retire a member without deleting its files (Admin only)", ""},
		{"access NODE LEVEL", "Set a device's client access (Admin only)", "Levels: none, viewer, operator, admin. This does not change voting rights."},
		{"recover --out NEW_FILE [--file CODE_FILE]", "Use a recovery code to become an Admin", "Run outside the TUI without --via. Read the current code from a private file or stdin. Save the replacement before submitting. Never pass a code on the command line."},
		{"revoke [--dir DEPLOYMENT_DIR] NODE", "Update offline certificate revocation lists", "Run outside the TUI on the signing host. The default root is GDAC_ROOT.\nDistribute revoked.der to nodes and clients, then restart daemons.\nVoter membership is unchanged."},
	},
	"job": {
		{"export JOB NEW_DIR [--path SUBDIR]", "Copy verified job outputs to a new directory", "Select a directory relative to outputs. Requires Operator access."},
		{"publish JOB SUBDIR NAME@VERSION", "Register a successful job's output directory in place", "Use a path relative to outputs. Follow progress with gdac job JOB."},
		{"retry-publish JOB NAME@VERSION", "Retry one failed publication without rerunning the job", ""},
		{"abandon-publish JOB NAME@VERSION", "Release one failed publication's reservation", "Keeps the output files. This publication cannot be retried."},
	},
	"package": {
		{"export NAME@VERSION NEW_DIR [--node NODE] [--path SUBDIR]", "Copy a verified package or subdirectory to a new directory", "Select a source with --node. Requires Operator access."},
		{"list [NAME@VERSION] [--node NODE] [--auto] [--unused-for 7d]", "Show replicas and transfers", "Use gdac --via VOTER package list --node WORKER to filter the catalog."},
		{"inspect NAME@VERSION [--node NODE]", "Show replicas and transfers for one version", ""},
		{"link /node/path NAME@VERSION [--node NODE] [--expected-digest HEX]", "Register an external package directory", publicationHelp},
		{"import /node/path NAME@VERSION [--node NODE] [--expected-digest HEX]", "Copy a package into managed storage", publicationHelp},
		{"verify NAME@VERSION [--node NODE]", "Check the contents of a replica", replicaTarget + "\nOn a mismatch, exit 1 and keep the invalid replica record on JSON stdout."},
		{"unlink NAME@VERSION [--node NODE]", "Unregister a link or published output without deleting files", replicaTarget},
		{"transfer NAME@VERSION --to NODE", "Request a copy on another node", "Any online storage node, including an entry, can send or receive packages.\nCheck error and done before polling gdac package list by ID. An existing copy can finish immediately with an empty ID."},
		{"pin NAME@VERSION [--node NODE]", "Protect a replica from cleanup", replicaTarget},
		{"unpin NAME@VERSION [--node NODE]", "Allow normal cleanup of a replica", replicaTarget},
		{"allow-auto NAME@VERSION true|false", "Set the automatic transfer policy for all versions of a package", ""},
		{"forget (NAME@VERSION | --broken) --node NODE [--dry-run | --apply]", "Forget missing or corrupted managed replicas without deleting files", "Select one voting host, worker or entry with --node.\n" + replicaRoute + "\nA named request applies unless you supply --dry-run. A --broken sweep previews\nunless you supply --apply. Pinned, busy, external and inaccessible replicas are\nprotected. Damaged files stay on disk. Version digests are retained."},
		{"rm NAME@VERSION --node NODE", "Remove one eligible managed replica", "Requires a protected surviving copy on a voting node. In-use, external and pinned copies are never deleted.\nPreview with gdac package prune NAME@VERSION --node NODE."},
		{"prune [NAME@VERSION | --auto] [--node NODE] [--unused-for 7d] [--dry-run | --apply]", "Preview or apply replica cleanup", replicaTarget + "\nPreview by default. Applying requires a selection and a protected copy on a voting node."},
	},
	"template": {
		{"list [--short | --shortstat]", "List saved templates and their requirements", summaries},
		{"new NAME", "Create a local template in the editor", ""},
		{"edit NAME", "Edit a local template", ""},
		{"show NAME", "Print the template TOML", ""},
		{"copy SOURCE NAME", "Copy a local template", ""},
		{"save JOB NAME", "Save a job as a template", "Requires Operator access."},
		{"rm NAME", "Remove a local template", ""},
	},
}

const replicaRoute = "For a voting target, --via must match. For a worker or entry, --via selects the serving voter."
const replicaTarget = "Select a voting host, worker or entry with --node. Defaults to the configured voting host.\n" + replicaRoute
const publicationHelp = replicaTarget + "\nUse an exact version, e.g. data@1.3.0-alpha.2. No wildcards or +build.\nFor a new version on a worker or entry, confirm the manifest interactively or supply\n--expected-digest with all 64 lowercase hex digits. Existing versions must match."

func helpFlag(arg string) bool { return arg == "--help" || arg == "-h" }

func (t helpTopic) verb() string {
	name, _, _ := strings.Cut(t.syntax, " ")
	return name
}

func lookupTopic(name string) (helpTopic, bool) {
	if parent, child, ok := strings.Cut(name, " "); ok {
		for _, topic := range subcommands[parent] {
			if topic.verb() == child {
				topic.syntax = parent + " " + topic.syntax
				return topic, true
			}
		}
		return helpTopic{}, false
	}
	for _, group := range helpGroups {
		for _, topic := range group.topics {
			if topic.verb() == name {
				return topic, true
			}
		}
	}
	return helpTopic{}, false
}

func showHelp(out io.Writer, args []string) error {
	if len(args) == 3 && args[0] == "runtime" && (args[1] == "setup" || args[1] == "check") && (args[2] == "native" || args[2] == "docker" || args[2] == "venv" || args[1] == "check" && args[2] == "--all") {
		args = args[:2]
	}
	if len(args) == 3 && args[0] == "node" && args[1] == "roots" && (args[2] == "list" || args[2] == "add" || args[2] == "remove") {
		args = args[:2]
	}
	if len(args) > 2 {
		return fmt.Errorf("usage: gdac help [COMMAND [ACTION]]")
	}
	r := terminalReport(out)
	if r == nil {
		r = &report{Writer: out}
	}
	if len(args) > 0 {
		name := strings.Join(args, " ")
		topic, ok := lookupTopic(name)
		if !ok {
			return fmt.Errorf("unknown command %q. See gdac help", name)
		}
		r.heading("Usage: gdac " + topic.syntax)
		r.line(0, "", topic.summary+".")
		if actions := subcommands[name]; actions != nil {
			fmt.Fprintln(r)
			for _, action := range actions {
				topicLine(r, action)
			}
			fmt.Fprintln(r)
			r.line(0, "2", "Use gdac help "+name+" COMMAND for details.")
		}
		if topic.detail != "" {
			fmt.Fprintln(r)
			for line := range strings.SplitSeq(topic.detail, "\n") {
				r.line(0, "", line)
			}
		}
		if strings.Contains(topic.syntax, "JOB") || name == "template" {
			fmt.Fprintln(r)
			r.line(0, "2", jobReference)
		}
		return nil
	}
	r.heading("GDAC Dispatches All Compute")
	r.line(0, "", "Usage: gdac [client options] <command> [options]")
	r.line(0, "2", "Client options: --dir CLIENT_DIR, --via NODE, --json")
	r.line(0, "2", "Use gdac --version for the local client version and revision.")
	r.line(0, "2", "Retry job or node policy changes with --request-id ID before the command.")
	for _, group := range helpGroups {
		fmt.Fprintln(r)
		r.heading(group.title)
		for _, topic := range group.topics {
			topicLine(r, topic)
		}
	}
	fmt.Fprintln(r)
	r.line(0, "", jobReference)
	r.line(0, "", "Use -s, --short or --shortstat with status, jobs, nodes, network list or template list.")
	r.line(0, "", "Use \"gdac help <command>\" for details. Try \"gdac help start\".")
	return nil
}

func topicLine(r *report, topic helpTopic) {
	if r.width > 0 && r.width < 55 {
		r.line(2, "1", topic.verb())
		r.line(4, "", topic.summary)
	} else {
		r.line(2, "", fmt.Sprintf("%-13s %s", topic.verb(), topic.summary))
	}
}

const jobReference = "JOB accepts a full ID, a unique prefix or an open job name. Use @name for names only or '#prefix' for IDs only. Quote the # in a shell."
