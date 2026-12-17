package main

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Only the selected project's object database is consulted. No checkout,
// subprocess, hooks, replace refs, external alternates, or network fetches.
type projectHistory struct {
	ctx                      context.Context
	root, meta, objects, tip string
	rootID, objectID         os.FileInfo
	shallow                  map[string]bool
	packs                    []*historyPack
	width                    int
	remaining                int64
	visits                   int
	chainBytes               int64
	pending                  map[string]bool
}

const historyMaxObject = 16 << 20
const historyMaxCompressed = historyMaxObject + (1 << 20)

var errHistory = errors.New("Incomplete or unsupported Git data. Keep the original repository for review")

func openProjectHistory(ctx context.Context, root string) (*projectHistory, error) {
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	g := &projectHistory{ctx: ctx, root: root, meta: filepath.Join(root, ".git"), shallow: map[string]bool{}, remaining: 1 << 30}
	var err error
	if g.rootID, err = safeExisting(root, true); err != nil {
		return nil, err
	}
	if _, err = safeExisting(g.meta, true); err != nil {
		return nil, errors.New("Select the project root with its own .git directory. Current files are still available")
	}
	for _, p := range []string{"commondir", "objects/info/alternates", "objects/info/http-alternates"} {
		if _, e := os.Lstat(filepath.Join(g.meta, filepath.FromSlash(p))); !os.IsNotExist(e) {
			return nil, errors.New("Shared or external Git storage is outside the selected project")
		}
	}
	g.objects = filepath.Join(g.meta, "objects")
	if g.objectID, err = safeExisting(g.objects, true); err != nil {
		return nil, errors.New("Git objects unavailable or linked")
	}
	if g.tip, err = readProjectTip(ctx, g.meta); err != nil {
		return nil, err
	}
	g.width = len(g.tip) / 2
	b, err := projectCopyReadStable(ctx, filepath.Join(g.meta, "shallow"), 1<<20)
	if err == nil {
		ids := strings.Fields(string(b))
		if len(ids) == 0 {
			return nil, errHistory
		}
		for _, s := range ids {
			if !g.validID(s) {
				return nil, errHistory
			}
			g.shallow[s] = true
		}
	} else if !os.IsNotExist(err) {
		return nil, errHistory
	}
	// Pin file IDs now. Windows may defer resolving a FileInfo to a
	// file ID until its first SameFile comparison.
	if err = g.current(); err != nil {
		return nil, err
	}
	if err = g.indexPacks(); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *projectHistory) validID(s string) bool { return len(s) == g.width*2 && projectGitOID(s) }
func (g *projectHistory) current() error {
	if err := g.ctx.Err(); err != nil {
		return err
	}
	root, e := safeExisting(g.root, true)
	if e != nil || !os.SameFile(root, g.rootID) {
		return errors.New("Project root changed during recovery")
	}
	dir, e := safeExisting(g.objects, true)
	if e != nil || !os.SameFile(dir, g.objectID) {
		return errors.New("Git object directory changed during recovery")
	}
	return nil
}

func gitHash(width int, raw []byte) []byte {
	if width == 20 {
		sum := sha1.Sum(raw)
		return sum[:]
	}
	sum := sha256.Sum256(raw)
	return sum[:]
}

func verifyGitObject(id, kind string, b []byte) bool {
	if !projectGitOID(id) {
		return false
	}
	header := fmt.Sprintf("%s %d\x00", kind, len(b))
	h := sha256.New()
	if len(id) == 40 {
		h = sha1.New()
	}
	io.WriteString(h, header)
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil)) == id
}

func projectVerifyGitBlob(oid string, b []byte) bool { return verifyGitObject(oid, "blob", b) }

func (g *projectHistory) inflate(raw []byte, limit int64) ([]byte, error) {
	if limit < 0 || limit > historyMaxObject+64 || len(raw) > historyMaxCompressed {
		return nil, errHistory
	}
	r := bytes.NewReader(raw)
	z, e := zlib.NewReader(r)
	if e != nil {
		return nil, errHistory
	}
	defer z.Close()
	available := min(limit, g.remaining)
	if available < 0 {
		return nil, errProjectBudget
	}
	data, e := io.ReadAll(io.LimitReader(&countedReader{ctx: g.ctx, r: z}, available+1))
	g.remaining -= int64(len(data))
	if g.remaining < 0 {
		return nil, errProjectBudget
	}
	if e != nil || int64(len(data)) > available || r.Len() != 0 {
		return nil, errHistory
	}
	return data, nil
}

func (g *projectHistory) object(id string, depth int) (kind string, body []byte, err error) {
	if !g.validID(id) || depth > 64 {
		return "", nil, errHistory
	}
	if err = g.current(); err != nil {
		return "", nil, err
	}
	if g.pending == nil {
		g.pending = map[string]bool{}
	}
	if g.pending[id] {
		return "", nil, errHistory
	}
	g.pending[id] = true
	defer delete(g.pending, id)
	g.visits++
	if g.visits > 100000 || g.remaining <= 0 {
		return "", nil, errProjectBudget
	}
	p := filepath.Join(g.objects, id[:2], id[2:])
	compressed, err := projectCopyReadStable(g.ctx, p, historyMaxCompressed)
	if err == nil {
		data, e := g.inflate(compressed, historyMaxObject+64)
		if e != nil {
			return "", nil, e
		}
		h, b, ok := bytes.Cut(data, []byte{0})
		if !ok || len(h) > 63 || len(b) > historyMaxObject {
			return "", nil, errHistory
		}
		k, n, ok := strings.Cut(string(h), " ")
		if !ok || n != strconv.Itoa(len(b)) {
			return "", nil, errHistory
		}
		kind, body = k, b
	} else if os.IsNotExist(err) {
		key, _ := hex.DecodeString(id)
		for _, pack := range g.packs {
			if i, ok := pack.find(key); ok {
				kind, body, err = pack.read(g, i, depth)
				break
			}
		}
		if err != nil {
			if errors.Is(err, errProjectBudget) || g.ctx.Err() != nil {
				return "", nil, err
			}
			return "", nil, errHistory
		}
	} else {
		return "", nil, errHistory
	}
	if (kind != "blob" && kind != "tree" && kind != "commit") || !verifyGitObject(id, kind, body) {
		return "", nil, errHistory
	}
	return kind, body, nil
}

func (g *projectHistory) commit(id string) (string, []string, error) {
	kind, data, e := g.object(id, 0)
	if e != nil {
		return "", nil, e
	}
	if kind != "commit" {
		return "", nil, errHistory
	}
	head, _, ok := bytes.Cut(data, []byte("\n\n"))
	if !ok || len(head) > 1<<20 {
		return "", nil, errHistory
	}
	first, rest, _ := bytes.Cut(head, []byte("\n"))
	tree, ok := strings.CutPrefix(string(first), "tree ")
	if !ok || !g.validID(tree) {
		return "", nil, errHistory
	}
	var parents []string
	for len(rest) > 0 {
		line, next, _ := bytes.Cut(rest, []byte("\n"))
		rest = next
		if !bytes.HasPrefix(line, []byte("parent ")) {
			break
		}
		p := string(line[7:])
		if !g.validID(p) || len(parents) >= 128 {
			return "", nil, errHistory
		}
		parents = append(parents, p)
	}
	if g.shallow[id] {
		parents = nil
	}
	return tree, parents, nil
}

// Resolve only a detached commit or the current branch. Never interpret a
// project-controlled ref name as an arbitrary pathname or Git argument.
func readProjectTip(ctx context.Context, meta string) (string, error) {
	head, err := projectCopyReadStable(ctx, filepath.Join(meta, "HEAD"), 4096)
	if err != nil {
		return "", errors.New("Git HEAD could not be verified")
	}
	line := strings.TrimSuffix(strings.TrimSuffix(string(head), "\n"), "\r")
	if projectGitOID(line) {
		return line, nil
	}
	ref, ok := strings.CutPrefix(line, "ref: ")
	local, err := filepath.Localize(ref)
	if !ok || err != nil || !strings.HasPrefix(ref, "refs/heads/") || strings.ContainsAny(ref, "\\:\r\n\t ") || strings.Contains(ref, "..") || !filepath.IsLocal(local) {
		return "", errors.New("Unsupported or unsafe Git HEAD reference")
	}
	b, err := projectCopyReadStable(ctx, filepath.Join(meta, local), 256)
	if err == nil {
		id := strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
		if projectGitOID(id) {
			return id, nil
		}
		return "", errors.New("Invalid current Git branch tip")
	}
	if !os.IsNotExist(err) {
		return "", errors.New("Could not verify the current Git branch")
	}
	packed, err := projectCopyReadStable(ctx, filepath.Join(meta, "packed-refs"), 8<<20)
	if err != nil {
		return "", errors.New("No readable local commit for this branch")
	}
	var found string
	for len(packed) > 0 {
		row, rest, _ := bytes.Cut(packed, []byte("\n"))
		packed = rest
		id, name, ok := bytes.Cut(row, []byte(" "))
		if ok && string(bytes.TrimSuffix(name, []byte("\r"))) == ref {
			if found != "" || !projectGitOID(string(id)) {
				return "", errors.New("Ambiguous or invalid packed branch tip")
			}
			found = string(id)
		}
	}
	if found == "" {
		return "", errors.New("No local commit for this branch")
	}
	return found, nil
}

func projectGitOID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// Read only local commits reachable from the selected tip. Visit nearer
// parents first, preserving Git's parent order within a merge.
func (c *projectCollector) collectGit(root string, options ProjectSalvageOptions) error {
	g, e := openProjectHistory(c.ctx, root)
	if e != nil {
		return e
	}
	if len(g.shallow) > 0 {
		c.warn("This project has shallow history. Older versions may be missing locally. No network fetch was attempted.")
	}
	pending := []string{g.tip}
	visited := map[string]bool{g.tip: true}
	blobs := map[string]bool{}
	for n := 0; n < len(pending) && n < projectHistoryCount(options.HistoryCommits); n++ {
		commit := pending[n]
		c.report("Reading Git snapshot " + commit[:12])
		tree, parents, e := g.commit(commit)
		if e != nil {
			return e
		}
		for _, parent := range parents {
			if !visited[parent] {
				visited[parent] = true
				pending = append(pending, parent)
			}
		}
		budget := c.limits.GitTreeBytes
		if e = c.historyTree(g, commit, tree, "", blobs, &budget, 0); e != nil {
			return e
		}
	}
	if e = g.current(); e != nil {
		return e
	}
	tip, e := readProjectTip(c.ctx, g.meta)
	if e != nil || tip != g.tip {
		return errors.New("Project history changed during recovery. Retry when the project is idle")
	}
	return nil
}

func (c *projectCollector) historyTree(g *projectHistory, commit, id, folder string, seen map[string]bool, budget *int64, depth int) error {
	if depth > 96 {
		return errProjectBudget
	}
	kind, tree, err := g.object(id, 0)
	if err != nil {
		return err
	}
	if kind != "tree" {
		return errHistory
	}
	*budget -= int64(len(tree))
	if *budget < 0 {
		return errProjectBudget
	}
	for len(tree) > 0 {
		if e := c.ctx.Err(); e != nil {
			return e
		}
		c.entries++
		if c.entries > c.limits.Entries {
			return errProjectBudget
		}
		// Bound the sum of expanded paths as well as encoded trees.
		*budget -= int64(len(folder))
		if *budget < 0 {
			return errProjectBudget
		}
		header, rest, ok := bytes.Cut(tree, []byte{0})
		if !ok || len(rest) < g.width {
			return errHistory
		}
		mode, raw, ok := bytes.Cut(header, []byte(" "))
		if !ok || len(raw) == 0 || len(raw) > 4096 || bytes.IndexByte(raw, '/') >= 0 {
			return errHistory
		}
		oid := hex.EncodeToString(rest[:g.width])
		tree = rest[g.width:]
		name := string(raw)
		if !utf8.Valid(raw) || !filepath.IsLocal(name) || name == "." || name == ".." || strings.ContainsAny(name, "\\:\r\n") {
			c.skipped++
			continue
		}
		rel := folder + name
		if len(rel) > 32767 {
			return errProjectBudget
		}
		switch string(mode) {
		case "40000", "040000":
			if projectSkipDirectory(name) || projectSecretName(name) {
				c.skippedFolders++
				continue
			}
			if e := c.historyTree(g, commit, oid, rel+"/", seen, budget, depth+1); e != nil {
				return e
			}
			continue
		case "100644", "100755":
		default:
			c.skipped++
			continue // includes symbolic links and submodules
		}
		if !projectSupportedPath(rel) {
			c.skipped++
			continue
		}
		key := rel + "\x00" + oid
		if seen[key] {
			c.duplicateCopies++
			continue
		}
		seen[key] = true
		c.report("Exporting Git version: " + rel + " @ " + commit[:12])
		kind, blob, e := g.object(oid, 0)
		if e != nil || kind != "blob" {
			if errors.Is(e, errProjectBudget) || c.ctx.Err() != nil {
				return e
			}
			c.warn(rel + ": unavailable or unverifiable historical file. This version was omitted")
			continue
		}
		if e = c.checkInput(int64(len(blob))); e != nil {
			if errors.Is(e, errProjectBudget) {
				return e
			}
			c.warn(rel + ": " + e.Error())
			continue
		}
		c.inputBytes += int64(len(blob))
		note := fmt.Sprintf("Git commit %s, blob %s. Historical snapshot may differ from the latest file. No checkout was performed", commit, oid)
		if _, e := os.Lstat(filepath.Join(g.root, filepath.FromSlash(rel))); os.IsNotExist(e) {
			note += ". This path is missing from the current project folder"
		}
		if e = c.addText(rel, g.root+" @ "+commit+":"+rel, blob, note, true); e != nil {
			return e
		}
	}
	return nil
}
