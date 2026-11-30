package bridge

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func testNameRegistry(t *testing.T, path string) *nameRegistry {
	t.Helper()
	names, err := openNameRegistry(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { names.db.Close() })
	return names
}

func TestNamePoolValidation(t *testing.T) {
	pool, err := parseAgentNamePool(agentNamePool)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{
		strings.Join(pool[:49], "\n"),
		agentNamePool + "Extra\n",
		strings.Join(append([]string{pool[1]}, pool[1:]...), "\n"),
		strings.Join(append([]string{"Bad Name"}, pool[1:]...), "\n"),
		strings.Join(append([]string{"1Name"}, pool[1:]...), "\n"),
	} {
		if _, err := parseAgentNamePool(text); err == nil {
			t.Fatalf("accepted invalid pool: %q", text)
		}
	}
}

func TestNameClaimOnlyAcceptsVersionOneWithoutClientPool(t *testing.T) {
	dir, root := fixture(t)
	for _, text := range []string{`{}`, `{"version":2}`, `{"version":1,"names":["Custom"]}`} {
		if err := os.WriteFile(filepath.Join(dir, "name-claim.json"), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		var claim agentNameClaim
		if err := readRecord(root, "name-claim.json", &claim); err == nil && claim.valid() {
			t.Fatalf("accepted invalid claim: %s", text)
		}
	}
	if err := publishRecord(root, "name-claim.json", agentNameClaim{Version: 1}); err != nil {
		t.Fatal(err)
	}
	var claim agentNameClaim
	if err := readRecord(root, "name-claim.json", &claim); err != nil || !claim.valid() {
		t.Fatalf("rejected the version-only claim: %v", err)
	}
}

func TestRegistryUsesAllSingleNamesThenPairsAndRemembersSessions(t *testing.T) {
	dir, _ := fixture(t)
	path := filepath.Join(dir, "names.db")
	n := testNameRegistry(t, path)
	pool, err := parseAgentNamePool(agentNamePool)
	if err != nil {
		t.Fatal(err)
	}
	claim := func(id, session string) string {
		t.Helper()
		name, err := n.claim(id, "generation", session, []string{"Peer Name"})
		if err != nil {
			t.Fatal(err)
		}
		return name
	}
	seen := make(map[string]bool)
	saved := make([]string, 52)
	for i := range saved {
		name := claim(fmt.Sprint(i), fmt.Sprint(i))
		if seen[name] || strings.Contains(name, " ") != (i >= 50) {
			t.Fatalf("incorrect allocation %d: %q", i, name)
		}
		saved[i], seen[name] = name, true
	}
	for i, want := range append(pool, pool[0]+" "+pool[1], pool[0]+" "+pool[2]) {
		if saved[i] != want {
			t.Fatalf("allocation %d = %q, want %q", i, saved[i], want)
		}
	}
	// Reopen the host database, not mailbox files, to restore allocations.
	if err := n.db.Close(); err != nil {
		t.Fatal(err)
	}
	n = testNameRegistry(t, path)
	if got := claim("2", "2"); got != saved[2] {
		t.Fatalf("reload renamed an existing address: %q", got)
	}
	for _, id := range []string{"0", "2", "50"} {
		if err := n.release(id, "generation"); err != nil {
			t.Fatal(err)
		}
	}
	if got := claim("resumed-single", "2"); got != saved[2] {
		t.Fatalf("resume ignored its saved name in favor of a lower free name: %q", got)
	}
	if got := claim("resumed-pair", "50"); got != saved[50] {
		t.Fatalf("resume shortened its saved pair while single names were free: %q", got)
	}
	if err := n.retain([]string{"replacement-generation"}); err != nil {
		t.Fatal(err)
	}
	name, err := n.claim("replacement", "replacement-generation", "2", nil)
	if err != nil || name != saved[2] {
		t.Fatalf("retiring registrations lost session preferences: %q, %v", name, err)
	}
}

func TestRegistryReservesLegacyNamesAndReportsExhaustion(t *testing.T) {
	dir, _ := fixture(t)
	n := testNameRegistry(t, filepath.Join(dir, "names.db"))
	pool, err := parseAgentNamePool(agentNamePool)
	if err != nil {
		t.Fatal(err)
	}
	legacy := append([]string{}, pool...)
	for _, first := range pool {
		for _, second := range pool {
			if first != second {
				legacy = append(legacy, first+" "+second)
			}
		}
	}
	last := legacy[len(legacy)-1]
	name, err := n.claim("last", "generation", "session", legacy[:len(legacy)-1])
	if err != nil || name != last {
		t.Fatalf("did not skip legacy single and pair reservations: %q, %v", name, err)
	}
	if _, err := n.claim("exhausted", "generation", "other-session", legacy); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("exhausted pool invented a fallback name: %v", err)
	}
}

func TestRegistrySerializesConcurrentClaimsAndRollsBackIncompleteAssignments(t *testing.T) {
	dir, _ := fixture(t)
	n := testNameRegistry(t, filepath.Join(dir, "names.db"))
	if _, err := n.db.Exec(`CREATE TRIGGER reject_preference BEFORE INSERT ON session_names
		BEGIN SELECT RAISE(ABORT, 'preference failed'); END;`); err != nil {
		t.Fatal(err)
	}
	if _, err := n.claim("failed", "generation", "session", nil); err == nil {
		t.Fatal("reported success when saving the preference failed")
	}
	if _, err := n.db.Exec("DROP TRIGGER reject_preference"); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	results := make(chan string, 3)
	for i := range 3 {
		wg.Go(func() {
			name, err := n.claim(fmt.Sprint(i), "generation", "same-session", nil)
			if err != nil {
				t.Error(err)
			}
			results <- name
		})
	}
	wg.Wait()
	close(results)
	seen := make(map[string]bool)
	for name := range results {
		if seen[name] {
			t.Fatalf("concurrent starts got duplicate name %q", name)
		}
		seen[name] = true
	}
	if !seen[strings.Split(agentNamePool, "\n")[0]] || len(seen) != 3 {
		t.Fatal("a failed transaction leaked its reservation")
	}
}

func TestRegistryRejectsInvalidDatabaseAndSymlinks(t *testing.T) {
	dir, _ := fixture(t)
	path := filepath.Join(dir, "invalid.db")
	if err := os.WriteFile(path, []byte("not a database"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := openNameRegistry(path); err == nil {
		t.Fatal("accepted an invalid database")
	}
	link := filepath.Join(dir, "linked.db")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}
	if _, err := openNameRegistry(link); err == nil {
		t.Fatal("followed a database symlink")
	}
}

func TestNamesStayReservedAcrossMissingPresenceAndRouterReloadUntilExplicitRetirement(t *testing.T) {
	dir, _ := fixture(t)
	dbPath := filepath.Join(dir, "names.db")
	d := daemon{regs: make(map[string]*registration)}
	mailbox, root := fixture(t)
	generation := randomID()
	if err := publishRecord(root, "generation", generation); err != nil {
		t.Fatal(err)
	}
	d.regs[generation] = &registration{mailbox: mailbox, generation: generation}
	newRouter := func() *messageRouter {
		r := &messageRouter{names: testNameRegistry(t, dbPath), agents: make(map[string]*liveAgent), retired: make(map[string]bool), pending: make(map[string]*pendingMessage)}
		t.Cleanup(func() {
			for _, a := range r.agents {
				a.root.Close()
			}
		})
		return r
	}
	claimAgent := func() simulatedAgent {
		a := newSimulatedAgent(t, mailbox)
		if err := publishRecord(a.root, "name-claim.json", agentNameClaim{Version: 1}); err != nil {
			t.Fatal(err)
		}
		return a
	}
	poll := func(r *messageRouter) {
		t.Helper()
		if err := r.discover(&d, time.Now()); err != nil {
			t.Fatal(err)
		}
		if err := r.assignNames(); err != nil {
			t.Fatal(err)
		}
	}
	a := claimAgent()
	legacy := newSimulatedAgent(t, mailbox)
	r := newRouter()
	poll(r)
	name := r.agents[a.id].identity.AgentName
	if r.agents[legacy.id].identity.AgentName != "Peer Name" {
		t.Fatal("renamed a legacy agent")
	}
	if err := a.root.Remove("presence.json"); err != nil {
		t.Fatal(err)
	}
	reloaded := newRouter()
	b := claimAgent()
	poll(reloaded)
	if reloaded.agents[b.id].identity.AgentName == name {
		t.Fatal("missing presence during reload freed the name")
	}
	if err := reloaded.names.release(a.id, "wrong-generation"); err != nil {
		t.Fatal(err)
	}
	a.refresh(t)
	poll(reloaded)
	if reloaded.agents[a.id].identity.AgentName != name {
		t.Fatal("recovery renamed the agent")
	}
	if err := a.root.Remove("presence.json"); err != nil {
		t.Fatal(err)
	}
	if err := publishRecord(a.root, "closed.json", closedRecord{Version: 1, ID: a.id}); err != nil {
		t.Fatal(err)
	}
	// Even an address absent from the replacement router can retire its claim.
	afterClose := newRouter()
	c := claimAgent()
	poll(afterClose)
	if afterClose.agents[c.id].identity.AgentName != name {
		t.Fatal("explicit retirement did not free the name")
	}
}

func TestDiscoveryRequiresValidClaimForUnnamedAgents(t *testing.T) {
	dir, root := fixture(t)
	generation := randomID()
	if err := publishRecord(root, "generation", generation); err != nil {
		t.Fatal(err)
	}
	d := daemon{regs: map[string]*registration{generation: {mailbox: dir, generation: generation}}}
	r := messageRouter{names: testNameRegistry(t, filepath.Join(dir, "names.db")), agents: make(map[string]*liveAgent), retired: make(map[string]bool)}
	t.Cleanup(func() {
		for _, a := range r.agents {
			a.root.Close()
		}
	})
	for _, claim := range []any{nil, agentNameClaim{Version: 2}, map[string]any{"version": 1, "names": []string{"Custom"}}, agentNameClaim{Version: 1}} {
		a := newSimulatedAgent(t, dir)
		var presence presenceRecord
		if err := readRecord(a.root, "presence.json", &presence); err != nil {
			t.Fatal(err)
		}
		presence.Agent.AgentName = ""
		if err := publishRecord(a.root, "presence.json", presence); err != nil {
			t.Fatal(err)
		}
		if claim != nil {
			if err := publishRecord(a.root, "name-claim.json", claim); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := r.discover(&d, time.Now()); err != nil {
		t.Fatal(err)
	}
	if len(r.agents) != 1 {
		t.Fatalf("discovered %d unnamed agents, want only valid claimant", len(r.agents))
	}
	if err := r.assignNames(); err != nil {
		t.Fatal(err)
	}
	for _, a := range r.agents {
		if a.identity.AgentName == "" {
			t.Fatal("valid unnamed claimant did not receive a host name")
		}
	}
}

func TestNamingFailureDoesNotBlockOtherAgentsOrDelivery(t *testing.T) {
	p := processFixture(t)
	p.cli("ensure")
	mailbox := messagingMailbox(t, p, "", "")
	broken := newSimulatedAgent(t, mailbox)
	healthy := newSimulatedAgent(t, mailbox)
	if err := broken.root.Mkdir("name-assignment.json", 0700); err != nil {
		t.Fatal(err)
	}
	for _, a := range []simulatedAgent{broken, healthy} {
		var presence presenceRecord
		if err := readRecord(a.root, "presence.json", &presence); err != nil {
			t.Fatal(err)
		}
		presence.Agent.AgentName = ""
		if err := publishRecord(a.root, "presence.json", presence); err != nil {
			t.Fatal(err)
		}
		if err := publishRecord(a.root, "name-claim.json", agentNameClaim{Version: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// Requests, inbox indexes, and receipts must work while naming keeps failing.
	var assigned agentNameAssignment
	waitFor(t, func() bool { return readRecord(healthy.root, "name-assignment.json", &assigned) == nil })
	list := healthy.response(t, healthy.request(t, agentRequest{Op: "list"}))
	if list.Self == nil || list.Self.AgentName != assigned.AgentName || len(list.Peers) != 1 {
		t.Fatalf("a broken peer blocked discovery or healthy naming: %+v", list)
	}
	request := broken.request(t, agentRequest{Op: "send", To: healthy.id, Text: "naming is optional"})
	incoming := healthy.incoming(t)
	healthy.acknowledge(t, incoming)
	if response := broken.response(t, request); response.Status != "queued" {
		t.Fatalf("naming failure blocked acknowledged delivery: %+v", response)
	}
	if err := broken.root.Remove("name-assignment.json"); err != nil {
		t.Fatal(err)
	}
	var repaired agentNameAssignment
	waitFor(t, func() bool { return readRecord(broken.root, "name-assignment.json", &repaired) == nil })
	list = healthy.response(t, healthy.request(t, agentRequest{Op: "list"}))
	if list.Self.AgentName != assigned.AgentName || repaired.AgentName == assigned.AgentName {
		t.Fatal("repair changed a live name or reused its reservation")
	}
}

func TestNameReconciliationOnlyWritesForRegistrationChangesAndRetriesFailures(t *testing.T) {
	dir, _ := fixture(t)
	names := testNameRegistry(t, filepath.Join(dir, "names.db"))
	generation := randomID()
	d := daemon{regs: map[string]*registration{generation: {mailbox: dir, generation: generation}}}
	r := messageRouter{names: names, agents: make(map[string]*liveAgent), retired: make(map[string]bool), pending: make(map[string]*pendingMessage)}
	if _, err := names.claim("stale", "old-generation", "old-session", nil); err != nil {
		t.Fatal(err)
	}
	if err := r.discover(&d, time.Now()); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := names.db.QueryRow("SELECT COUNT(*) FROM agent_names").Scan(&count); err != nil || count != 0 {
		t.Fatalf("startup did not reconcile stale reservations: count=%d, err=%v", count, err)
	}
	if _, err := names.claim("live", generation, "live-session", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := names.db.Exec("PRAGMA query_only = ON"); err != nil {
		t.Fatal(err)
	}
	if err := r.discover(&d, time.Now()); err != nil {
		t.Fatalf("an unchanged registration set attempted a database write: %v", err)
	}
	delete(d.regs, generation)
	if err := r.discover(&d, time.Now()); err == nil {
		t.Fatal("registration removal must reconcile reservations")
	}
	if _, err := names.db.Exec("PRAGMA query_only = OFF"); err != nil {
		t.Fatal(err)
	}
	if err := r.discover(&d, time.Now()); err != nil {
		t.Fatalf("failed reconciliation was not retried: %v", err)
	}
	if err := names.db.QueryRow("SELECT COUNT(*) FROM agent_names").Scan(&count); err != nil || count != 0 {
		t.Fatalf("registration removal left a reservation: count=%d, err=%v", count, err)
	}
}
