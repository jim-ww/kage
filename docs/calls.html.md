# Calls

Voice, video and screen sharing.

Voice and video calls work with other XMPP clients that do calls (Conversations, Dino, Monal, ...). Everything for calls is in the call menu, [`ctrl+g`](https://jim-ww.github.io/kage/keys.html.md#call_menu) in a chat: call, answer, mute, camera, share your screen, hang up. While a call is up, a bar at the top shows it, with its keys.

## Video

The other side's video opens in a window of its own, played by `mpv`. Your camera is read with `ffmpeg`; [`calls.video_quality`](https://jim-ww.github.io/kage/config.html.md#calls.video_quality) sets how much bandwidth your video takes, and can also be changed from the call menu during a call.

## Sharing your screen

kage records the screen with [`calls.screen_recorder`](https://jim-ww.github.io/kage/config.html.md#calls.screen_recorder): `gpu-screen-recorder` or `wf-recorder`. With PipeWire, the sound your other programs play can go along with it; kage's own sound, the call, is left out so the other side doesn't hear itself.

[`calls.video_args`](https://jim-ww.github.io/kage/config.html.md#calls.video_args) passes your own options to the capture programs, for a camera that needs a particular format, or a different frame rate.

## Sound

Pick the microphone and speakers from the call menu, under *Audio devices*; kage remembers them.

## When a call doesn't connect

Calls go directly between the two of you: kage asks a public STUN server how you're seen from outside, and the two sides try every route they find. That gets through most home routers. It doesn't use relays (TURN) yet, so between two strict networks, such as some mobile or office ones, a call may ring and never connect.
