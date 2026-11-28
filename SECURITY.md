# Security Policy

## Supported versions

Only the latest release is supported with security fixes.

## Reporting a vulnerability

Please do not open a public issue for a vulnerability that could expose secrets or allow code execution.

Use GitHub's private vulnerability reporting on
[Ohhu/EnvBox](https://github.com/Ohhu/EnvBox/security/advisories/new), or contact the maintainer through
the GitHub profile. Include reproduction steps, affected version and impact. We aim to acknowledge within
72 hours and to publish a coordinated fix within 90 days.

## Design and threat model

EnvBox manages secrets that are often present in a developer's shell. The design assumes:

- The macOS user account is trusted.
- The operating system, Keychain and code signing chain are trusted.
- EnvBox is not App Sandboxed because it must edit `~/.zshrc` and invoke `launchctl`; it uses Hardened Runtime
  and minimal entitlements instead.
- A compromised user session or malware with the user's privileges is out of scope.
- Environment variables are inherently visible to processes that inherit them; EnvBox cannot hide values
  from the applications that receive them.

### Local vault

Windows uses the same document format with a different key store: 32 random bytes protected by DPAPI
(`CryptProtectData`, current-user scope, `CRYPTPROTECT_UI_FORBIDDEN`) and kept in `%LOCALAPPDATA%\EnvBox\vault.key`.
There is no Keychain-style device binding; the key is readable by any process running as the same user,
which matches the threat model stated above.

- Document: JSON envelope with format, version, Keychain key ID and ciphertext.
- Encryption: AES-256-GCM with a fresh random nonce for every save. Authenticated additional data:
  `EnvBox.Vault.v1|keyID=...`.
- Key: 32 random bytes generated with `SecRandomCopyBytes`, stored as a generic password in the login
  Keychain, non-synchronizing, accessible only while the device is unlocked and only on this device.
- Keychain access is scoped to the EnvBox service and account. The key is never written to app data or logs.
- If Keychain access is denied, saving fails closed. EnvBox never writes a plaintext fallback. Ad-hoc builds may
  prompt again after an update because their code signature changes; production distribution should use Developer ID.
- File permissions: containing directory `0700`, vault `0600`. Writes are atomic.
- If the Keychain item is lost, the vault cannot be decrypted. EnvBox refuses to silently replace the key
  because doing so would destroy existing configurations.
- Imported or malformed vaults fail closed and are never overwritten while locked.

### Portable exports

- PBKDF2-HMAC-SHA256 with 600,000 iterations and a fresh 16-byte salt.
- AES-256-GCM with authenticated additional data `EnvBox.Export.v1`.
- The password is never stored. A lost password cannot be recovered.
- Envelope header fields that affect interpretation (format, version, KDF, iteration count and salt) are
  bound into the AES-GCM AAD and cannot be changed undetected. `createdAt` is advisory metadata only.
- Tampering with authenticated header fields results in decryption failure.
- Import validates format version, KDF, iteration bounds, salt size, sealed size, schema, profile count,
  total variable count and every variable before merging. Files are read with a hard 20 MB bound and the
  decrypted aggregate value payload is capped at 8 MB.
- On macOS, imports always create new profiles and regenerate internal IDs. Windows `envbox import` keeps the archive IDs and rejects name or ID collisions before writing anything; they cannot overwrite an existing profile.

### CLI secret input

- Only enabled **non-secret** entries are published to the user environment, shell snapshots or the CLI child environment. The CLI removes known secret keys from the inherited environment, including disabled entries and keys marked secret in other profiles, before overlaying the active public entries.
- `envbox exec --secret-stdin KEY -- PROGRAM [ARGS...]` reads one enabled secret from the active encrypted vault and sends its UTF-8 bytes to the chosen program's stdin without appending a newline. No plaintext file, environment entry, argument substitution or MCP reveal step is involved. Secret metadata has no length or value fingerprint.
- The recipient is trusted code; it can print, persist or forward its input. CLI output is not a redaction boundary. Unrelated secrets supplied by the user or the OS are not a sandboxed resource. Same-user processes with access to the vault/key and programs holding old environment blocks are outside this isolation guarantee.
- On upgrade, open EnvBox and reapply or deactivate the active profile. Only keys previously published by EnvBox are withdrawn; this cannot revoke existing process environments, logs or copies returned by an earlier MCP server. Remove the old MCP registration, restart affected clients and rotate previously disclosed credentials.

### Shell and launchd

- macOS activation passes public values directly to `launchctl` with validated key names. The optional Zsh
  snapshot uses POSIX single-quote escaping; neither path evaluates values as commands.
- Environment variable names and values are validated for length, NUL bytes and duplicates.
- `launchctl` is invoked with fixed, absolute paths.
- Reading the environment starts the user's login shell (Zsh or Bash), which executes their own startup
  files. This is opt-in configurable and never evaluates variable values.
- The activation script `~/.envbox/active.zsh` is only written when Shell integration is installed. It is
  required to be plaintext for shells to read it, is created with directory mode `0700` and file mode
  `0600`, and contains a warning comment. Removing integration deletes it. Applying a profile while
  integration is disabled does not create a plaintext activation file.
- Shell integration is opt-in. EnvBox only edits a delimited block in `~/.zshrc`, preserves the rest of the
  file, resolves symlinked dotfiles, and never changes unrelated content.
- Before rewriting `.zshrc`, EnvBox checks that the file did not change after it was read, refuses to edit
  malformed/unpaired managed markers, and stores up to five mode-`0600` backups in `~/.envbox/backups`.
  Removing integration removes only the managed block and the activation script.
- EnvBox does not automatically execute arbitrary profile values. A value that is intentionally a command
  substitution (for example `$(...)`) is exported literally; it is not evaluated by EnvBox. Shells may
  evaluate inherited values if the user chooses to use them that way.

### Clipboard

- Sensitive copies are marked with `org.nspasteboard.ConcealedType` so well-behaved clipboard managers
  do not persist them.
- Sensitive copies are optionally cleared after 45 seconds, and only if the pasteboard still contains the
  value EnvBox placed there. The timer stops if EnvBox quits.
- Clipboard contents are visible to other processes with pasteboard access; this is an OS-level limitation.
- The Windows build does not implement sensitive clipboard handling yet, so clipboard marks and auto-clear are macOS only.

### Network and analytics

- The macOS build contains no networking code, telemetry, analytics, crash reporting or third-party SDKs.
- The Windows build ships an opt-out update check: it contacts the GitHub Releases API only when updating is
  enabled, and sends no identifiers, configuration or variable values (see [docs/WINDOWS-UPDATE.md](docs/WINDOWS-UPDATE.md)).
- Release builds are compiled from source in GitHub Actions. Signing/notarization credentials are supplied as
  repository secrets and are not present in artifacts.

### Updates

The macOS build does not self-update; users install releases from GitHub. Verify `SHA256SUMS.txt` when
downloading from an untrusted mirror.

The Windows build updates itself from GitHub Releases. An installer runs only after the GitHub asset digest,
the published `SHA256SUMS-windows-amd64.txt` (when the release ships one) and the Authenticode signer thumbprint embedded at build time
all match; unsigned builds fall back to a manual download link.

## Hardening notes for contributors

- Never log variable values, passphrases, salts or derived keys.
- Do not display a secret by default.
- Do not write plaintext configuration to temporary files.
- Keep subprocess output bounded; `ProcessRunner` caps captured stdout/stderr and has an exit deadline.
- Keep export/import cryptography off the main actor.
- Preserve file permissions on atomic dotfile rewrites.
- Add regression tests for shell escaping, parser limits and crypto tampering.
