# [cloudeng.io/ai/agentmgr](https://pkg.go.dev/cloudeng.io/ai/agentmgr?tab=doc)


# cloudeng.io/ai/`agentmgr` runtime.main_main·f: function main is undeclared
in the main package


## External Markdown Files Included Here

### `agentmgr` Permissions Management Design (DESIGN.md)

#### 1. Overview

`agentmgr` (`cloudeng.io/ai/agentmgr`) will provide `claude` and `agy` subcommands that read one or more YAML permission files in the format supported by `cloudeng.io/cmdutil/permissions` (`../../go.pkgs/cmdutil/permissions`) and translate them into agent-specific permission configurations for **Claude Code** (`claude`) and **Antigravity CLI** (`agy`).

The generated permissions can be used in three modes against an agent's existing configuration file:
1. **Merge**: Combine generated rules with the agent's existing permissions while preserving unrelated settings.
2. **Replace**: Replace the agent's existing permission rules with the generated rules while preserving unrelated settings.
3. **Compare**: Diff the generated permissions against the agent's existing permissions for auditing and drift detection.

---

#### 2. Goals & Non-Goals

##### Goals
- Use `cloudeng.io/cmdutil/permissions` (`ParseYAMLFiles` and `Config`) as the single source of truth for defining agent permissions across `claude` and `agy`.
- Support reading multiple YAML files (merged by `ParseYAMLFiles`) with optional variable expansion (`cmdyaml.WithExpandMapping` / `WithExpandEnv`).
- Translate `cmdutil/permissions` rules into valid `settings.json` / `settings.local.json` permission entries for `claude` and `agy`.
- Support **merge**, **replace**, and **compare** workflows without clobbering non-permission keys (e.g., `enabledMcpjsonServers`, `sandbox`, `verbosity`, `defaultMode`) in target JSON files.
- Surface clear diagnostics when a `cmdutil/permissions` construct cannot be represented faithfully in a target agent's format.

##### Non-Goals
- Runtime process sandboxing or OS-level enforcement (handled by `cmdutil/permissions` runtime consumers or the agent's own sandbox).
- Translating agent-specific `settings.json` files *back* into `cmdutil/permissions` YAML.
- Managing non-permission agent configuration (MCP servers, hooks, rules) in this phase, though the CLI hierarchy should accommodate them later.

---

#### 3. CLI Design

`agentmgr` uses `cloudeng.io/cmdutil/subcmd` and `cloudeng.io/cmdutil/flags`. Subcommands are structured by agent, then resource (`permissions`), then operation:

```text
agentmgr
├── claude
│   └── permissions
│       ├── merge   [flags] <yaml-file>...
│       ├── replace [flags] <yaml-file>...
│       ├── compare [flags] <yaml-file>...
│       └── show    [flags]
└── agy
    └── permissions
        ├── merge   [flags] <yaml-file>...
        ├── replace [flags] <yaml-file>...
        ├── compare [flags] <yaml-file>...
        └── show    [flags]
```

> **Design note:** Placing `merge`, `replace`, and `compare` under `<agent> permissions` keeps the top-level `<agent>` namespace clean for future subcommands (e.g., `mcp`, `rules`, `skills`).

##### Common Flags
| Flag | Default | Description |
|------|---------|-------------|
| `--scope` | `local` (claude) / `user` (agy) | Target config scope (see Section 4). Mutually exclusive with `--target`. |
| `--target` | `""` | Explicit path to the agent's JSON settings file. Overrides `--scope`. |
| `--on-unsupported` | `error` | Handling of `cmdutil/permissions` rules that cannot be translated: `error`, `warn`, or `ignore`. |
| `--var` | `[]` | Repeatable `KEY=VALUE` variable overrides for `${VAR}` expansion in YAML. |
| `--expand-env` | `false` | Allow `${VAR}` expansion from the host environment. |

##### Operation-Specific Flags
- **`merge` & `replace`**:
  - `--dry-run` (`bool`, default `false`): Print the resulting JSON (or summary) to stdout without modifying the target file.
  - `--backup` (`bool`, default `false`): Write a `<target>.bak` copy before modifying an existing file.
  - `--conflict-policy` (`merge` only, default `deny-wins`): How to handle a rule that appears in both existing `allow`/`ask` and generated `deny` (or vice versa): `deny-wins`, `keep`, or `error`.
  - `--clear-ask` (`replace` only, default `false`): Also clear `permissions.ask` instead of preserving existing `ask` rules.
- **`compare`**:
  - `--format` (`text` | `json` | `unified`, default `text`): Output format for differences.
  - `--verbose` (`bool`, default `false`): Include unchanged rules in `text` output.
  - **Exit codes**: `0` if in sync, `2` if differences exist, `1` on usage/parse/IO errors.
- **`show`**:
  - `--global-only` (`bool`, default `false`): Display only global permissions.
  - `--local-only` (`bool`, default `false`): Display only local permissions. (Default when neither is set: both, tagged `[global]` / `[local]`.)
  - `--global-target`, `--local-target`: Optional path overrides for global and local settings files.
  - `--format` (`text` | `json`, default `text`): Output format.

---

#### 4. Target Formats & File Locations

##### 4.1 Claude Code (`claude`)
Target files by `--scope`:
- `user`: `~/.claude/settings.json`
- `project`: `.claude/settings.json`
- `local`: `.claude/settings.local.json`

Schema:
```json
{
  "permissions": {
    "allow": [
      "Bash(go test *)",
      "Read(//Users/dev/project/**)",
      "Edit(src/**)",
      "WebFetch(domain:pkg.go.dev)"
    ],
    "ask": [
      "Bash(git push *)"
    ],
    "deny": [
      "Read(./.env)",
      "Bash(rm -rf *)"
    ]
  },
  "enabledMcpjsonServers": ["..."]
}
```
Evaluation order in Claude Code is `deny` -> `ask` -> `allow`.

##### 4.2 Antigravity CLI (`agy`)
Target files by `--scope`:
- `user`: `~/.gemini/antigravity-cli/settings.json`
- `shared`: `~/.gemini/config/config.json`
- `project`: `~/.gemini/config/projects/<project-id>.json` (or specified via `--target`)

Schema:
```json
{
  "permissions": {
    "allow": [
      "command(git status)",
      "command(regex:^git log.*)",
      "read_file(./src/**)"
    ],
    "ask": [
      "read_file(.env)"
    ],
    "deny": [
      "shell(rm -rf /)"
    ]
  },
  "sandbox": {
    "enabled": true
  }
}
```
Evaluation order in `agy` is `deny` -> `ask` -> `allow`.

---

#### 5. Input Parsing & Translation Model

##### 5.1 Parsing & Validation with `cmdutil/permissions`
1. **Parse**: Call `permissions.ParseYAMLFiles(ctx, files, opts...)` with `cmdyaml.WithStrictFields(true)` and optional expansion (`cmdyaml.WithExpandMapping` / `cmdyaml.WithExpandEnv`).
2. **Validate & Resolve**:
   `cmdutil/permissions` supports `permissions` (named sets), `apply_permissions`, `network` (`netacl(...)`), `use(...)` nesting/cycle checks, and `ParseFileGlob` / `ParseNetTarget` validation during `Config.Compile`.
   - `agentmgr` should compile the `Config` using a dedicated `permissions.Registry` (or `UnsupportedFuncs` for unsupported groups such as `signal`) so that all `use(...)` references, `apply_permissions`, regexes, file globs, and network ACLs are validated by `cmdutil/permissions` itself.
   - Because `Policy.CheckAction` evaluates a single runtime `argv` whereas `agentmgr` performs **static translation** of all rules in `Config`, `agentmgr` will build an intermediate representation (IR) from the resolved `Config` rules (expanding `use(...)` and `apply_permissions` in the same sorted-name order as `Config.Compile`).

##### 5.2 Semantic Mapping Table

| `cmdutil/permissions` Construct | Claude Code (`claude`) | Antigravity CLI (`agy`) | Notes / Caveats |
|---|---|---|---|
| `deny` (`DenySpec.Match`) | `deny`: `Bash(<glob>)` | `deny`: `command(regex:<re>)` or `command(<lit>)` | Claude `Bash(...)` uses `*` globs, not Go regexes; unconvertible regexes trigger `--on-unsupported`. |
| `allow` (`ActionSpec.Match`) | `allow`: `Bash(<glob>)` | `allow`: `command(regex:<re>)` or `command(<lit>)` | Same regex-to-glob translation rules apply for Claude. |
| `ActionMatch{Program, Args}` | `Bash(<program> <args...>)` | `command(<program> <args...>)` | If `Args` is nil, append ` *` / `.*`. |
| `read_glob(p)` / `!read_glob(p)` | `Read(<p>)` in `allow` / `deny` | `read_file(<p>)` in `allow` / `deny` | Claude absolute paths may require `//abs/path` prefix normalization. |
| `write_glob(p)` / `!write_glob(p)` | `Edit(<p>)` in `allow` / `deny` | `write_file(<p>)` in `allow` / `deny` | `Edit` covers file modification/creation in Claude. |
| `exec_glob(p)` / `!exec_glob(p)` | `Bash(<p>)` or unsupported | `command(<p>)` or unsupported | Configurable via `--on-unsupported` if agent lacks a dedicated exec-path rule. |
| `read_regex` / `write_regex` / `exec_regex` | Unsupported (glob-only) | Supported where regex matcher applies | Triggers `--on-unsupported` for Claude. |
| `netacl(name)` -> `DomainACLConfig` | `WebFetch(domain:<host>)` | `web_fetch` / domain rule | `Allow` -> `allow`, `Deny` -> `deny`. `AllowAll` triggers `--on-unsupported` or wildcard. |
| `netacl(name)` -> `URLACLConfig` | `WebFetch(<prefix>*)` | `web_fetch` / URL prefix rule | `AllowPrefixes` / `DenyPrefixes` map directly; `AllowRegexps` triggers `--on-unsupported` for Claude. |
| `net_connect`, `IPACLConfig`, `PortACLConfig` | Unsupported | Unsupported | L4/IP/port rules are OS-sandbox concerns; handled via `--on-unsupported`. |
| `action(...)` / `!action(...)` (nested) | Flattened with warning or unsupported | Flattened with warning or unsupported | Neither agent supports per-command scoped sub-permissions in `settings.json`. |
| `env_*` (`env_new`, `env_allow`, `env_rm`, `env_set`, `env_file`) | Unsupported (ignored/warned) | Unsupported (ignored/warned) | Environment filtering is not part of `permissions.{allow,deny,ask}`. |
| `signal(...)` | Unsupported | Unsupported | Process signalling is an OS-sandbox concern. |

##### 5.3 Regex-to-Glob Translation for Claude `Bash(...)`
Since `cmdutil/permissions` `Match` patterns are Go regular expressions (e.g., `^git\s+status$`, `^go\s+test(\s+.*)?$`, `^git\s+push\b`), the Claude translator will implement a deterministic recognizer for common anchored command regexes:
- Strip leading `^` and trailing `$`.
- Replace `\s+` with a single space.
- Recognize trailing `(\s+.*)?`, `\s+.*`, or `\b` as a trailing ` *` wildcard.
- Unescape literal regex tokens (e.g., `\.`, `\-`, `\/`).
- If the remaining pattern still contains regex metacharacters (`[`, `]`, `(`, `)`, `|`, `+`, `?`, `{`, `}`), fail/warn according to `--on-unsupported`.

---

#### 6. Operations: Merge, Replace, and Compare

All three operations share a common JSON document layer that reads the target file as `map[string]any` (using `encoding/json` or `json.RawMessage` per top-level field) so that all non-`permissions` keys and unknown fields within `permissions` (e.g., `defaultMode`) are preserved verbatim.

##### 6.1 Merge
1. Load existing target JSON (if missing, start with `{}`).
2. Extract existing `permissions.allow`, `permissions.ask`, `permissions.deny` string slices.
3. For each generated `deny` and `allow` rule:
   - Deduplicate against existing rules in the same list.
   - Check cross-list conflicts:
     - `deny-wins` (default): if a generated `deny` rule exists in `allow` or `ask`, remove it from `allow`/`ask` and emit a notice; if a generated `allow` rule exists in `deny`, keep `deny` and warn.
     - `keep`: append without removing from other lists.
     - `error`: abort with a conflict error.
4. Preserve deterministic ordering (existing rules in original order, followed by newly added rules in sorted order).
5. Write atomically (write temp file in target directory + `os.Rename`), unless `--dry-run` is set.

##### 6.2 Replace
1. Load existing target JSON (if missing, start with `{}`).
2. Replace `permissions.allow` and `permissions.deny` with the generated slices (sorted/deduplicated).
3. Preserve `permissions.ask` unless `--clear-ask` is specified.
4. Preserve all other top-level keys in the target JSON.
5. Write atomically unless `--dry-run` is set.

##### 6.3 Compare
1. Load existing target JSON (if missing, treat existing `allow`/`deny` as empty).
2. Compute set differences separately for `allow` and `deny`:
   - **Added (`+`)**: in generated, missing from existing.
   - **Removed (`-`)**: in existing, missing from generated.
   - **Unchanged (`=`)**: present in both (printed only with `--verbose`).
   - **Conflicts**: rules present in `allow` on one side and `deny` on the other.
3. Render output in `--format=text`, `--format=json`, or `--format=unified` (unified diff of the formatted `permissions` JSON).
4. Exit `0` if no differences, `2` if differences exist.

---

#### 7. Package Layout

```text
agentmgr/
├── main.go                       # subcmd entrypoint
├── cmdusage.go                   # gousage-generated usage doc
├── DESIGN.md                     # this document
└── internal/
    └── perms/
        ├── loader.go             # YAML parsing (cmdutil/permissions) + var expansion
        ├── ir.go                 # Agent-neutral IR & unsupported-rule diagnostics
        ├── claude.go             # IR -> Claude rules + regex-to-Bash-glob translator
        ├── agy.go                # IR -> agy rules
        ├── settings.go           # JSON load/preserve/atomic-write for settings files
        └── ops.go                # Merge, Replace, Compare implementations
```

---

#### 8. Testing Strategy

- **Unit tests (`internal/perms`)**:
  - YAML parsing with `use()`, `apply_permissions`, `network` (`netacl`), `deny`, `allow`.
  - Regex-to-glob translation cases (exact, prefix, `\b`, `(\s+.*)?`, rejected complex regexes).
  - Translation to Claude and `agy` formats, including `--on-unsupported` (`error`, `warn`, `ignore`).
  - `Merge` deduplication, conflict resolution (`deny-wins`, `keep`, `error`), and preservation of unrelated JSON keys (`enabledMcpjsonServers`, `sandbox`, `defaultMode`).
  - `Replace` with and without `--clear-ask`, preserving unrelated JSON keys.
  - `Compare` output formats (`text`, `json`, `unified`) and exit-code behavior.
- **CLI integration tests**:
  - End-to-end `subcmd` invocation with temporary config directories and sample `cmdutil/permissions` YAML files.


