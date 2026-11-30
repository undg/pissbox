package bridge

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"syscall"

	_ "modernc.org/sqlite"
)

var simpleAgentName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9]{0,31}$`)

//go:embed agent-names.txt
var agentNamePool string

type agentNameClaim struct {
	Version int `json:"version"`
}

type agentNameAssignment struct {
	Version    int    `json:"version"`
	ID         string `json:"id"`
	Generation string `json:"generation"`
	AgentName  string `json:"agentName"`
}

type nameRegistry struct {
	db       *sql.DB
	poolJSON string
}

func openNameRegistry(path string) (*nameRegistry, error) {
	pool, err := parseAgentNamePool(agentNamePool)
	if err != nil {
		return nil, err
	}
	poolJSON, err := json.Marshal(pool)
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err := file.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS agent_names (
			agent_id TEXT PRIMARY KEY,
			generation TEXT NOT NULL,
			name TEXT NOT NULL UNIQUE
		);
		CREATE TABLE IF NOT EXISTS session_names (
			session_id TEXT PRIMARY KEY,
			name TEXT NOT NULL
		);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &nameRegistry{db: db, poolJSON: string(poolJSON)}, nil
}

func (c agentNameClaim) valid() bool {
	return c.Version == 1
}

func parseAgentNamePool(text string) ([]string, error) {
	pool := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if len(pool) != 50 {
		return nil, errors.New("agent name pool must contain exactly 50 names")
	}
	seen := make(map[string]bool, len(pool))
	for _, name := range pool {
		if !simpleAgentName.MatchString(name) || seen[name] {
			return nil, fmt.Errorf("invalid or duplicate agent name %q", name)
		}
		seen[name] = true
	}
	return pool, nil
}

// A transaction reserves the name and saves the session preference together.
// SQLite owns uniqueness and reload persistence; heartbeats never free names.
func (n *nameRegistry) claim(id, generation, session string, legacy []string) (string, error) {
	tx, err := n.db.Begin()
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	var name string
	err = tx.QueryRow("SELECT name FROM agent_names WHERE agent_id = ? AND generation = ?", id, generation).Scan(&name)
	if err == nil {
		return name, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	legacyJSON, _ := json.Marshal(append([]string{}, legacy...))
	err = tx.QueryRow(`
		WITH pool AS (SELECT value AS name, CAST(key AS INTEGER) AS ordinal FROM json_each(?)),
		candidates AS (
			SELECT name, ordinal AS priority FROM pool
			UNION ALL
			SELECT a.name || ' ' || b.name, 50 + a.ordinal * 50 + b.ordinal
			FROM pool a CROSS JOIN pool b WHERE a.name != b.name
		)
		INSERT INTO agent_names (agent_id, generation, name)
		SELECT ?, ?, name FROM candidates
		WHERE name NOT IN (SELECT name FROM agent_names)
		  AND name NOT IN (SELECT value FROM json_each(?))
		ORDER BY name = (SELECT name FROM session_names WHERE session_id = ?) DESC, priority
		LIMIT 1 RETURNING name`, n.poolJSON, id, generation, string(legacyJSON), session).Scan(&name)
	if err != nil {
		return "", err
	}
	if _, err := tx.Exec(`INSERT INTO session_names (session_id, name) VALUES (?, ?)
		ON CONFLICT(session_id) DO UPDATE SET name = excluded.name`, session, name); err != nil {
		return "", err
	}
	return name, tx.Commit()
}

func (n *nameRegistry) release(id, generation string) error {
	_, err := n.db.Exec("DELETE FROM agent_names WHERE agent_id = ? AND generation = ?", id, generation)
	return err
}

func (n *nameRegistry) retain(generations []string) error {
	active, _ := json.Marshal(append([]string{}, generations...))
	_, err := n.db.Exec("DELETE FROM agent_names WHERE generation NOT IN (SELECT value FROM json_each(?))", string(active))
	return err
}

func (r *messageRouter) assignNames() error {
	var legacy []string
	for _, a := range r.agents {
		if a.nameClaim == nil {
			var claim agentNameClaim
			if readRecord(a.root, "name-claim.json", &claim) == nil && claim.valid() {
				a.nameClaim = &claim
			}
		}
		if a.nameClaim == nil {
			legacy = append(legacy, a.identity.AgentName)
		}
	}
	var nameErr error
	for id, a := range r.agents {
		if a.nameClaim == nil || a.assignedName != "" {
			continue
		}
		name, err := r.names.claim(id, a.registration, a.identity.SessionID, legacy)
		if err != nil {
			nameErr = errors.Join(nameErr, fmt.Errorf("claim agent name %s: %w", id, err))
			continue
		}
		assignment := agentNameAssignment{Version: 1, ID: id, Generation: a.registration, AgentName: name}
		if err := publishRecord(a.root, "name-assignment.json", assignment); err != nil {
			nameErr = errors.Join(nameErr, fmt.Errorf("publish agent name %s: %w", id, err))
			continue
		}
		a.assignedName = name
		a.identity.AgentName = name
	}
	return nameErr
}
