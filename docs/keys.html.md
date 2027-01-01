# Keys

Every key binding, where it works, and how to change it.

A few keys do most things: [`tab`](https://jim-ww.github.io/kage/keys.html.md#switch) moves between panes, arrows or `j`/`k` move in them, [`enter`](https://jim-ww.github.io/kage/keys.html.md#select_send) opens or sends, [`esc`](https://jim-ww.github.io/kage/keys.html.md#back) goes back. Everything else is in a menu, and every menu item shows the letter that picks it. [`ctrl+h`](https://jim-ww.github.io/kage/keys.html.md#help) lists these keys inside kage.

In a chat, `↑` with nothing typed selects the last message; then plain letters act on it, as its menu shows.

## Changing them

Any key below can be changed in the config file's `[keybinds]` table, by the name in the last column. Give a key, or a list of keys:

```
[keybinds]
call_menu = "ctrl+g"
message_up = ["ctrl+k", "up"]
```

Keys are written as kage sees them: `a`, `ctrl+a`, `alt+a`, `enter`, `esc`, `tab`, `up`, `pgdown`, .... Combinations with both `ctrl` and `shift` only reach kage in terminals with the Kitty keyboard protocol (kitty, foot, WezTerm, Ghostty, Alacritty, ...); elsewhere, bind those actions to something else.

## Everywhere

| Keys | Does | Name |
| --- | --- | --- |
| `q` `ctrl+c` | quit kage (the background service keeps running) | `quit` |
| `esc` | go back: close a screen, menu or prompt, or leave the chat | `back` |
| `tab` | move focus to the next pane | `switch` |
| `ctrl+h` | show every key binding | `help` |
| `ctrl+a` | settings: the current account's, privacy and kage's own | `account_menu` |
| `ctrl+l` | lock kage until the storage password is typed | `lock` |
| `ctrl+\` | focus the chat list | `focus_chats` |
| `ctrl+shift+\` | show or hide the chat list | `toggle_sidebar` |

## Chat list

| Keys | Does | Name |
| --- | --- | --- |
| `l` `right` | open the selected chat | `chat_open` |
| `enter` | select; in a chat, send the message being written | `select_send` |
| `m` | the selected chat's menu | `chat_menu` |
| `n` | start a chat: add a contact, join or create a group chat | `new_chat` |
| `r` | rename the selected chat | `rename_chat` |
| `p` | pin or unpin the selected chat | `pin_chat` |
| `h` | hide the selected chat | `hide_chat` |

## Accounts

| Keys | Does | Name |
| --- | --- | --- |
| `a` | add an account (accounts pane) | `add_account` |
| `c` | manage contacts (accounts pane) | `contacts` |
| `u` | the account's OMEMO devices (accounts pane) | `omemo_devices` |
| `v` | set or remove the account's avatar (accounts pane) | `avatar_menu` |

## Messages

| Keys | Does | Name |
| --- | --- | --- |
| `ctrl+k` `up` | select the previous message | `message_up` |
| `ctrl+j` `down` | select the next message | `message_down` |
| `ctrl+u` | move up half a page of messages | `half_page_up` |
| `ctrl+d` | move down half a page of messages | `half_page_down` |
| `ctrl+end` | jump to the latest message | `jump_latest` |
| `ctrl+/` `ctrl+_` `ctrl+shift+/` | search the open chat | `search` |
| `ctrl+r` | reply to the selected message | `reply` |
| `ctrl+e` | edit the selected message if it's yours, else your last one | `edit` |
| `ctrl+shift+d` | delete the selected message | `delete` |
| `ctrl+shift+t` | resend a message that failed to send | `retry` |
| `ctrl+t` | react to the selected message | `react` |
| `ctrl+y` | copy the selected message; a picture is copied as the image | `yank` |
| `ctrl+i` | details of the selected message | `info` |
| `ctrl+x` | expand or collapse a long message | `expand` |
| `ctrl+o` | open the selected message's links and attachments | `open` |
| `ctrl+s` | save the selected message's links and attachments | `save` |
| `ctrl+shift+s` | save them, asking where first | `save_as` |

## Message box

| Keys | Does | Name |
| --- | --- | --- |
| `ctrl+f` | attach a file | `attach_file` |
| `ctrl+v` | paste the clipboard: a picture or long text is attached as a file, short text typed in | `paste` |
| `ctrl+shift+v` | paste the clipboard's text into the message, however long | `paste_text` |
| `backspace` | drop the selected attachment from the message being written | `remove_attachment` |

## File picker

| Keys | Does | Name |
| --- | --- | --- |
| `ctrl+s` | change the file picker's sort order | `sort_file_picker` |

## Messages

| Keys | Does | Name |
| --- | --- | --- |
| `ctrl+g` | the call menu: call, answer, mute, video, hang up | `call_menu` |

## Message box

| Keys | Does | Name |
| --- | --- | --- |
| `ctrl+`` | grow or shrink the message box | `expand_input` |
| `ctrl+shift+e` | erase the message being written | `erase_draft` |
| `ctrl+shift+y` | copy the message being written | `copy_draft` |
| `ctrl+z` | undo a change to the message being written | `undo` |
| `ctrl+shift+z` | redo it | `redo` |

## Questions

| Keys | Does | Name |
| --- | --- | --- |
| `y` `Y` | answer yes to a question | `confirm_yes` |
| `n` `N` `esc` | answer no to a question | `confirm_no` |
