# Calls

Voice, video and screen sharing.

Voice and video calls work with other XMPP clients that do calls (Conversations, Dino, Monal, ...). Everything for calls is in the call menu, [`ctrl+g`](https://jim-ww.github.io/kage/keys.html.md#call_menu) in a chat: call, answer, mute, camera, share your screen, hang up. While a call is up, a bar at the top shows it, with its keys.

A call from someone who doesn't see your presence still rings, but they aren't told it's ringing, or that you're busy, so the call doesn't give away that you're online. They find out when you answer.

## Video

The other side's video opens in a window of its own, played by `mpv`. Your camera is read with `ffmpeg`; [`calls.video_quality`](https://jim-ww.github.io/kage/config.html.md#calls.video_quality) sets how much bandwidth your video takes, and can also be changed from the call menu during a call.

## Sharing your screen

kage records the screen with [`calls.screen_recorder`](https://jim-ww.github.io/kage/config.html.md#calls.screen_recorder): `gpu-screen-recorder` or `wf-recorder`. With PipeWire, the sound your other programs play can go along with it; kage's own sound, the call, is left out so the other side doesn't hear itself.

[`calls.video_args`](https://jim-ww.github.io/kage/config.html.md#calls.video_args) passes your own options to the capture programs, for a camera that needs a particular format, or a different frame rate.

## Sound

Pick the microphone and speakers from the call menu, under *Audio devices*; kage remembers them.

## Keypad tones

A call that reaches a phone line through a gateway sometimes needs digits pressed, for a voice menu or a PIN. *Keypad tones* in the call menu sends them: type `0`-`9`, `*`, `#` (or `A`-`D`) and press [`enter`](https://jim-ww.github.io/kage/keys.html.md#select_send).

## Making sure nobody listens in

Calls are encrypted between the two of you, but your servers pass on the keys, and one could put its own in their place. To rule that out, open the call menu during the call and read each other the *Code*: if yours are the same, nobody is in between. Between two kages the code stays the same from call to call, so comparing it once will do: kage warns if the key of a contact who kept theirs changes later, as it also does when they set up kage anew. Other clients use a new key for every call, and don't show this code.

## Hiding your IP address

Connecting directly tells the other side your IP address, and so roughly where you are. [`calls.relay`](https://jim-ww.github.io/kage/config.html.md#calls.relay) sends calls, and files sent directly, through a relay instead: with `"strangers"`, those with people who aren't your contacts; with `"all"`, everyone's. They then only see the relay's address. The relay, a TURN server, sees yours, but not what's said, which stays encrypted between the two of you. kage never connects directly in its place: without a relay the call isn't made, or can't be answered, and it says so. The next section is about where relays come from.

An account behind a [proxy](https://jim-ww.github.io/kage/how.html.md) always uses a relay, one that takes TCP.

## When a call doesn't connect

Calls go directly between the two of you when they can: the two sides try every route they find. To find routes through home routers, kage asks a STUN server how you're seen from outside. Between two strict networks, such as some mobile or office ones, no direct route works, and the call goes through a relay, a TURN server.

kage uses the STUN and TURN servers your XMPP server offers (XEP-0215), as other XMPP clients do. Most public servers offer them; if yours doesn't, a call may ring and never connect. You can add your own with [`ice_servers.url`](https://jim-ww.github.io/kage/config.html.md#ice_servers.url), [`ice_servers.username`](https://jim-ww.github.io/kage/config.html.md#ice_servers.username) and [`ice_servers.password_cmd`](https://jim-ww.github.io/kage/config.html.md#ice_servers.password_cmd), a command printing the password, run as each call starts (or [`ice_servers.password`](https://jim-ww.github.io/kage/config.html.md#ice_servers.password), written in the file):

```
[[ice_servers]]
url = "turn:turn.example.org:3478"
username = "me"
password_cmd = "pass show turn"
```

Without any, kage offers only your own addresses, which works on the same network.
