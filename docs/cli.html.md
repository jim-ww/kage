# Command line

kage with nothing else opens it; the commands are for scripts and the occasional fix.

## Commands

### `kage`

Open kage, starting its background service if it isn't running.

### `kage daemon`

Control kage's background service.

### `kage daemon start`

Start the background service if it isn't already running.

### `kage daemon status`

Report whether the background service is running.

### `kage daemon stop`

Stop the running background service.

### `kage export <output.json> [flags]`

Export message history to a JSON file.

|  |  |
| --- | --- |
| `--account stringArray` | only export this account's messages (bare JID; repeatable). Default: every configured account |
| `--jid stringArray` | only export chats with this peer (bare JID; repeatable). Default: every chat |

### `kage import <input.json> [flags]`

Import a previously exported message history.

|  |  |
| --- | --- |
| `--map stringArray` | reassign messages from one account to another on import, as from=to (bare JIDs; repeatable). Messages from accounts not named here import under their original account |

### `kage storage`

Manage local storage encryption.

### `kage storage rotate-key`

Encrypt stored messages under a new key.

Make a new key for local storage encryption. New messages are encrypted with it from now on, and the stored ones are re-encrypted with it by kage's background service, which carries on if this command is interrupted. The old key is dropped once nothing is encrypted with it. The storage password stays the same.

## Flags for every command

|  |  |
| --- | --- |
| `-c, --config file` | the config file to use, in place of ~/.config/kage/config.toml |
| `--debug` | log in detail to ~/.config/kage/debug.log, like config.toml's debug = true or the KAGE_DEBUG environment variable |
| `--debug-xml` | log everything sent to and received from the server to ~/.config/kage/xml.log, messages included, for when kage and another client don't understand each other |
