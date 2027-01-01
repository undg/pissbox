package launcher

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Main returns an exit status after releasing this launch's bridge registration.
// Resources are always relative to the resolved executable in .cache/bin.
func Main(args []string) int {
	executable, err := os.Executable()
	if err != nil {
		return fail("%s", err)
	}
	executable, err = filepath.EvalSymlinks(executable)
	if err != nil {
		return fail("%s", err)
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(executable)))
	host, _ := os.Hostname()
	return run(root, host, args)
}

func run(root, host string, args []string) int {
	if len(args) > 0 && args[0] == "--complete" {
		if err := requestCompletion(args[1:], os.Stdout); err != nil {
			return fail("%s", err)
		}
		return 0
	}
	o, err := parse(args)
	if err != nil {
		return fail("%s", err)
	}
	if o.help {
		cmd := newCLI(&options{})
		cmd.SetOut(os.Stdout)
		cmd.SetHelpTemplate(helpText(root))
		if err := cmd.Help(); err != nil {
			return fail("%s", err)
		}
		return 0
	}
	if o.version {
		fmt.Fprintf(os.Stdout, "pissbox %s\n", resolveVersion())
		return 0
	}
	if o.completion != "" {
		if err := writeCompletion(o.completion, os.Stdout); err != nil {
			return fail("%s", err)
		}
		return 0
	}
	if len(o.secrets) > 0 && (o.deleteDir != "" || o.list || o.bridgeStop || o.bridgeReload) {
		return fail("--secret cannot be combined with list, delete, bridge-stop, or bridge-reload")
	}
	p := newProcesses()
	defer p.close()
	if len(o.mcpOff) > 0 {
		return p.mcpOff(o)
	}
	if o.deleteDir != "" || o.list {
		return p.manage(o)
	}
	if o.bridgeStop || o.bridgeReload {
		binary := bridgeBinary(root)
		if !executable(binary) {
			return fail("Matching host bridge binary is missing or unsupported.")
		}
		op := "stop"
		if o.bridgeReload {
			op = "reload"
		}
		return p.command(binary, []string{op}, os.Stdin, os.Stdout, os.Stderr)
	}
	pi := fallback(o.piDir, fallback(os.Getenv("PISSBOX_PI_DIR"), filepath.Join(root, "pi-agent")))
	state := fallback(o.stateDir, os.Getenv("PISSBOX_STATE_DIR"))
	if state == "" {
		var err error
		state, err = defaultStateDir()
		if err != nil {
			return fail("Cannot determine shared state directory: %s", err)
		}
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail("%s", err)
	}
	if len(o.workspaces) == 0 {
		o.workspaces = []string{cwd}
	}
	primary := o.workspaces[0]
	if !filepath.IsAbs(primary) {
		primary = cwd + "/" + primary
	}
	var workspaces workspaceSet
	for _, workspace := range o.workspaces {
		workspaces.append(workspace)
	}
	project, status := p.readProject(primary)
	if status != 0 {
		return status
	}
	if !o.ignoreConfig {
		for _, configured := range project.Workspaces {
			workspace, err := expandWorkspaceHome(configured)
			if err != nil {
				return fail("%s", err)
			}
			if !filepath.IsAbs(workspace) {
				workspace = primary + "/" + workspace
			}
			if !isDir(workspace) {
				return fail("Configured workspace directory does not exist: %s", workspace)
			}
			workspace, err = physical(workspace)
			if err != nil {
				return fail("%s", err)
			}
			workspaces.append(workspace)
		}
	}
	if !isDir(pi) {
		return fail("Pi directory does not exist: %s", pi)
	}
	pi, err = physical(pi)
	if err != nil {
		return fail("%s", err)
	}
	skills, err := localSkillsDir(cwd)
	if err != nil {
		return fail("%s", err)
	}
	mounts := append(append([]string{}, workspaces.paths...), pi, state)
	if skills != "" {
		mounts = append(mounts, skills)
	}
	requireMcpDefaults := len(o.mcpOn) == 1 && strings.EqualFold(o.mcpOn[0], "all")
	global, status := loadGlobalConfig(root, cwd, mounts, requireMcpDefaults)
	if status != 0 {
		return status
	}
	if len(o.mcpOn) > 0 {
		o.selectedMcp, err = selectMcpServers(o.mcpOn, global.MCP.Servers)
		if err != nil {
			return fail("%s", err)
		}
	}
	secrets := mergeSecrets(accessibleSecrets(global.Secrets, o.secrets), o.secrets)
	staged := len(project.Isolated) > 0 || len(secrets) > 0 || o.shell || len(o.mcpOn) > 0
	var registrations []registeredSecret
	if len(secrets) > 0 {
		if status := p.checkSbxSecretFlag(); status != 0 {
			return status
		}
		registrations, err = prepareSecrets(secrets)
		if err != nil {
			return fail("%s", err)
		}
	}
	if staged {
		primary, err = validateIsolation(primary, state, project.Isolated)
		if err != nil {
			return fail("%s", err)
		}
	}
	if status := p.prepareRelease(root); status != 0 {
		return status
	}
	if err := linkSettings(pi, settingsProfile(host)); err != nil {
		return fail("%s", err)
	}
	if err := os.MkdirAll(state, 0777); err != nil {
		return fail("%s", err)
	}
	state, err = physical(state)
	if err != nil {
		return fail("%s", err)
	}
	workspaces.append(pi)
	workspaces.append(state)
	// Static mode prevents agents discovering host registrations on their own.
	// Existing-sandbox attaches below never change the saved MCP mode.
	sbxArgs := []string{"run", "--env", "PISSBOX_PI_DIR=" + pi, "--env", "PISSBOX_STATE_DIR=" + state, "--env", "PISSBOX_WORKSPACE_DIR=" + primary, "--static-mcp", "none"}
	if skills != "" {
		workspaces.append(skills)
		sbxArgs = append(sbxArgs, "--env", "PISSBOX_SKILLS_DIR="+skills)
	}
	if o.name != "" {
		sbxArgs = append(sbxArgs, "--name", o.name)
	}
	kit, err := networkKit(state, global.Network)
	if err != nil {
		return fail("Prepare global network permissions: %s", err)
	}
	if kit != "" {
		defer os.RemoveAll(kit)
		sbxArgs = append(sbxArgs, "--kit", kit)
	}
	bridge := registration{processes: p, disableClipboardImages: global.Clipboard.Images != nil && !*global.Clipboard.Images}
	defer bridge.stop()
	isolation := ""
	if staged {
		// Shell mode also uses the mailbox: get SBX's assigned name without starting Pi.
		isolation, err = os.MkdirTemp(state, "isolation.")
		if err != nil {
			return fail("%s", err)
		}
		sbxArgs[0] = "create"
		sbxArgs = append(sbxArgs, "--env", "PISSBOX_ISOLATION_DIR="+isolation)
		for _, s := range registrations {
			sbxArgs = append(sbxArgs, "--env", s.Env+"="+s.Placeholder)
		}
	} else {
		bridge.start(root, pi, state)
	}
	sbxArgs = append(sbxArgs, bridge.env...)
	// Retain the legacy resource spelling passed to SBX; its ordering is public.
	sbxArgs = append(sbxArgs, root+"/bin/../sbx-kit")
	sbxArgs = append(sbxArgs, workspaces.paths...)
	if isolation == "" {
		sbxArgs = append(sbxArgs, o.piArgs()...)
	}
	diagnostic, status := p.initial(sbxArgs)
	if status != 0 && o.recreate {
		name := conflictName(diagnostic, isolation != "", o.name)
		if name == "" {
			return status
		}
		replaced, recreateStatus := p.recreate(name, o)
		if !replaced {
			return recreateStatus
		}
		// Retry creation once. Never attach or delete again if this fails.
		_, status = p.initial(sbxArgs)
		if status != 0 {
			return status
		}
	}
	if status == 0 {
		if isolation == "" {
			return 0
		}
		name, status := p.finishCreation(primary, state, isolation, project.Isolated, registrations)
		if status != 0 {
			return status
		}
		return p.openSession(root, pi, state, name, o, &bridge)
	}
	bridge.stop()
	name := conflictName(diagnostic, isolation != "", o.name)
	if name == "" {
		return status
	}
	return p.existing(root, pi, state, name, o, &bridge)
}

var ordinaryConflict = regexp.MustCompile(`sandbox '([^']+)' already exists and can't be given new workspaces`)
var createConflict = regexp.MustCompile(`sandbox "([A-Za-z0-9][A-Za-z0-9_.-]*)" already exists for this workspace; pass --name to create another, or start the existing sandbox`)
var namedCreateConflict = regexp.MustCompile(`sandbox '([A-Za-z0-9][A-Za-z0-9_.-]*)' already exists; connect to the existing sandbox`)

func conflictName(diagnostic string, isolated bool, requested string) string {
	pattern := ordinaryConflict
	if isolated {
		if requested != "" {
			pattern = namedCreateConflict
		} else {
			pattern = createConflict
		}
	}
	match := pattern.FindStringSubmatch(diagnostic)
	if len(match) == 0 {
		return ""
	}
	if isolated && requested != "" && match[1] != requested {
		return ""
	}
	return match[1]
}
func (p *processes) existing(root, pi, state, name string, o options, bridge *registration) int {
	showMenu := !o.yes && !o.continued && !o.shell
	if showMenu {
		fmt.Fprintf(os.Stderr, "Sandbox '%s' already exists.\n\n  p) Open Pi [default]\n  c) Continue previous Pi session\n  s) Open shell\n  d) Delete sandbox\n  q) Quit\n\n", name)
	}
	for {
		choice := "p"
		if showMenu {
			fmt.Fprint(os.Stderr, "Choose [P/c/s/d/q]: ")
			var status int
			choice, status = p.readInput(true)
			fmt.Fprintln(os.Stderr)
			if status != 0 {
				return status
			}
		}
		switch strings.ToLower(choice) {
		case "", "p", "c", "s":
			if status := p.sbx("exec", "--user", "1000", name, "sh", "-eu", "-c", readinessProbe, "pissbox-readiness"); status != 0 {
				return status
			}
			o.shell = o.shell || strings.EqualFold(choice, "s")
			o.continued = o.continued || strings.EqualFold(choice, "c")
			return p.openSession(root, pi, state, name, o, bridge)
		case "d":
			fmt.Fprintln(os.Stderr, "Deletion loses sandbox-local data. Mounted host files remain.")
			yes, status := p.confirm("Do you want to delete it? [y/N]")
			if status != 0 {
				return status
			}
			if yes {
				return p.sbx("rm", "--force", name)
			}
			return 0
		case "q":
			return 0
		default:
			fmt.Fprintln(os.Stderr, "Please choose p, c, s, d, or q.")
		}
	}
}

func (p *processes) openSession(root, pi, state, name string, o options, bridge *registration) int {
	if o.shell {
		return p.sbx("exec", "-it", name, "bash")
	}
	if len(o.mcpOn) > 0 {
		if status := p.changeMcp("load", name, o.selectedMcp); status != 0 {
			return status
		}
	}
	bridge.start(root, pi, state)
	attach := append([]string{"run", "--name", name}, bridge.env...)
	return p.sbx(append(attach, o.piArgs()...)...)
}

func defaultStateDir() (string, error) {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		cache = filepath.Join(home, ".cache")
	}
	return filepath.Join(cache, "pissbox"), nil
}
