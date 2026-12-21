# ARTEX V0.5 tool compatibility on the Mac installation

This inventory compares the supplied Linux/ARM64 V0.5 package with `/Users/mac/Downloads/artex-2.2.0-darwin-arm64`. It was checked on 2026-12-21. Linux executable bytes were not copied to Mac host-tool paths.

## Host and local tool paths

The existing local manifest declares native Mac ARM64 host tools `suo5`, `chisel`, `gogo`, `naabu`, `httpx`, `katana`, `fscan`, `ligolo-proxy`, `nuclei`, `ffuf`, `nmap`, `impacket`, `nxc`, `pypykatz`, and `penelope`.

Mac ARM64 equivalents are staged in `data/tools` for all runnable V0.5 top-level host commands

| Tool | Version and check |
| --- | --- |
| `dalfox` | Homebrew 3.3.0, Darwin ARM64, version/help invoked |
| `feroxbuster` | Homebrew 2.14.0, Darwin ARM64, version invoked |
| `gobuster` | Homebrew 3.8.2, Darwin ARM64, local manifest hash checked |
| `gospider` | Upstream release v1.1.6 `macos_arm64` asset, help invoked. The downloaded archive SHA-256 is `4e9f2c6cb86db53bf87416377585dfc2f4304b37881ef6d41392f71d96b799c0`. |
| `upx` | Homebrew 5.3.1, Darwin ARM64, version invoked |
| `apktool` | Homebrew 3.0.3 with Homebrew OpenJDK, version invoked |
| `jadx` | Homebrew 1.5.7 with Homebrew OpenJDK, version invoked |
| `mihomo` | Homebrew 1.19.35, Darwin ARM64, version and architecture checked. It remains a manual command. No service was started. |

Their installed paths and SHA-256 digests are recorded in `data/tools/tools-manifest.local.json`. The V0.5 directory, subdomain and port wordlists are copied under `data/tools/wordlists`. The existing `dirsearch`, `oneforall`, `dnsx`, `subfinder`, `frpc`, `frps`, and `suo5-payloads` are retained. Darwin ARM64 `ligolo-agent` and other target artifacts remain in the target-payload inventory.

The existing Mac Nuclei template tree remains intact under `data/tools/nuclei-templates`. The complete V0.5 tree is separately retained at `data/resources/offline-v05-complete-v2/nuclei-templates`, including path conflicts. Nuclei supports repeated `-t` paths, so a task can add the V0.5 tree while keeping the current Mac tree. V0.5 wordlists are also retained under the offline resource snapshot and surfaced to imported Skills as reference paths.

## Dependencies and boundaries

The V0.5 update notes say its ARM64 package uses system `python3` and does not bundle `python313`. The Mac installation has its own Python `dirsearch` deployment, so that Linux interpreter bundle is not needed as a Mac host binary.

The V0.5 `data/tools/mcp/fofa_mcp.py` source is preserved in the verified offline snapshot. A separate FOFA implementation is already present in the Mac capability package. The imported V0.5 script is not automatically registered as an enabled MCP server, and no credentials or service were created by this port.

The app's `start.sh` appends its local `data/tools` directory and `/opt/homebrew/bin` to PATH without replacing existing system commands. A running app process keeps its old environment until the user restarts it manually. Tool hashes and compatibility are checked by the existing local manifest diagnostics. Version/help checks do not mean that any tool was used against a target or that its optional service mode was started.
