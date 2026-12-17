//go:build python_toml

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Python's standard-library TOML parser, with isolated mode and no site imports.
// Only structural type paths and sanitized error locations cross stdout; never values.
const tomlPython = `import sys, json, re, datetime
try:
 import tomllib
except ImportError:
 sys.exit(3)
try:
 data = tomllib.loads(sys.stdin.buffer.read().decode('utf-8'))
except tomllib.TOMLDecodeError as e:
 msg = str(e)
 line = getattr(e, 'lineno', 0) or 0
 col = getattr(e, 'colno', 0) or 0
 if not line:
  m = re.search(r'\(at line (\d+), column (\d+)\)$', msg)
  if m: line, col = map(int, m.groups())
 reason = 'invalid TOML syntax'
 for prefix, label in [('Cannot overwrite','duplicate or conflicting key'),('Cannot redefine','duplicate or conflicting table'),('Cannot mutate','conflicting table definition'),('Unterminated','unterminated string, array or table'),('Invalid value','invalid value'),('Illegal character','illegal character'),('Expected','expected TOML delimiter or value'),('Invalid statement','invalid statement'),('Unescaped','invalid string escape')]:
  if msg.startswith(prefix): reason = label; break
 if 'end of document' in msg and not line:
  reason += ' near end of document'
 print(json.dumps({'state':'invalid','line':line,'column':col,'reason':reason})); sys.exit(0)
except (ValueError, RecursionError, OverflowError):
 print(json.dumps({'state':'unavailable','reason':'configuration exceeds parser limits or cannot be decoded'})); sys.exit(0)
shape = {}
def visit(v,p):
 t=type(v)
 if p: shape[json.dumps(p, ensure_ascii=True, separators=(',',':'))]= {dict:'table',list:'array',str:'string',bool:'bool',int:'integer',float:'float',datetime.datetime:'datetime',datetime.date:'date',datetime.time:'time'}[t]
 if t is dict:
  for k,x in v.items(): visit(x,p+[k])
 elif t is list:
  for i,x in enumerate(v): visit(x,p+[i])
try:
 visit(data,[])
 print(json.dumps({'state':'valid','shape':shape},ensure_ascii=True,separators=(',',':')))
except (RecursionError, MemoryError, KeyError):
 print(json.dumps({'state':'unavailable','reason':'configuration structure exceeds parser limits'}))
`

type pythonCandidate struct {
	path string
	args []string
}

func fullTOML(b []byte) tomlResult {
	candidates := pythonCandidates()
	if p := os.Getenv("CODEX_RECOVERY_PYTHON"); p != "" {
		// An explicit user-provided absolute interpreter path overrides auto-discovery.
		candidates = []pythonCandidate{{p, nil}}
	}
	for _, p := range candidates {
		if !filepath.IsAbs(p.path) || strings.Contains(strings.ToLower(p.path), "windowsapps") {
			continue
		}
		st, err := os.Stat(p.path)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		args := append(append([]string{}, p.args...), "-I", "-S", "-B", "-c", tomlPython)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		cmd := exec.CommandContext(ctx, p.path, args...)
		// Never import from the scanned directory or run shell commands.
		cmd.Dir = filepath.Dir(p.path)
		cmd.Stdin = bytes.NewReader(b)
		setParserProcess(cmd)
		raw, err := cmd.Output()
		cancel()
		if err != nil || len(raw) > 32*1024*1024 {
			continue
		}
		var r tomlResult
		if json.Unmarshal(raw, &r) == nil && (r.State == "valid" || r.State == "invalid" || r.State == "unavailable") {
			return r
		}
	}
	return tomlResult{State: "unavailable", Reason: "Python 3.11+ standard-library TOML parser unavailable or failed; use a trusted local Python installation or the native build"}
}
