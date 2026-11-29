# Security Policy

[简体中文](SECURITY.zh-CN.md)

## Supported versions

Security fixes target the latest tagged release and `main`.

## Reporting a vulnerability

Do not open a public issue for credential exposure, permission bypass, prompt injection impact, or remote code execution.

Report privately through the repository's GitHub Security Advisory feature. Include:

- affected version or commit
- reproduction steps
- expected and actual behavior
- impact
- suggested mitigation

## Credential handling

- Real model keys belong in ignored local configuration.
- Do not attach configuration files or logs containing secrets.
- If a key is committed or shared, revoke it immediately and rotate it.

## Tool safety

- All tools must run with least privilege.
- Write and irreversible tools require policy checks.
- Untrusted content cannot grant tool permission.
- Tool output size and execution time must be bounded.
