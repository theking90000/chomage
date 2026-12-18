# Debian machine observation

`Discover` and `Inspect` accept one canonical IP address, an optional port, a previously verified Ed25519 host public key and an unencrypted SSH identity supplied in memory. The default port is 22. Supply the host key as a single canonical OpenSSH public line without a comment or trailing newline. The caller owns the credential buffer.

- `Discover` reports candidate hardware facts and checks every supplied pin. Confirm candidates independently before recording the machine.
- `Inspect` requires the architecture, firmware, hardware UUID, active MAC, whole disk path and exact disk capacity.

Both functions connect directly as root, run the embedded [read-only script](inspect.sh) and return a single observation. The probe has a five-second dial limit and a 25-second overall limit. It rejects output above 1 MiB, any stderr, incomplete records and nonzero exits. It uses no SSH configuration, aliases, agent, interactive prompts or automatic trust enrollment.

Supported guests are Debian 13 KVM with amd64 BIOS or arm64 UEFI, a plain root partition and a GPT or MBR disk. The root mount's device number selects the whole disk. Kernel partition offsets and capacities are converted to bytes and checked against the block inventory. Routes cover the active link's IPv4 and IPv6 main tables. Missing lockdown and UEFI Secure Boot evidence is reported as `unknown`.

Use `errors.Is` to distinguish invalid pins, an unreachable endpoint, authentication failure, identity mismatch, incomplete evidence and an unsupported machine. A failure returns zero facts. An unreachable endpoint gives no evidence that a machine was retired. A successful observation grants no permission to install or change anything.

The test suite uses synthetic inventories, ephemeral keys and an in-memory SSH pair. It opens no listener and contacts no host.
