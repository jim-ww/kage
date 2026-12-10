# Install

kage runs on Linux. Pick whichever way you install software.

## Prebuilt binaries

Each [release](https://github.com/jim-ww/kage/releases) has binaries to download.

## With Go

```
go install github.com/jim-ww/kage@latest
```

Needs a recent Go, and a C compiler with ALSA's headers for calls (without them, kage still builds, without calls).

## With Nix

Try it without installing:

```
nix run github:jim-ww/kage
```

Or add the flake to your system:

```
inputs.kage.url = "github:jim-ww/kage";
# environment.systemPackages = [ inputs.kage.packages.${system}.default ];
```

### Home Manager

The flake's Home Manager module writes the [configuration](https://jim-ww.github.io/kage/config.html.md) for you; `settings` takes the same keys as the config file.

```
home-manager.sharedModules = [ inputs.kage.homeManagerModules.default ];

programs.kage = {
  enable = true;
  settings = {
    storage.password_cmd = "cat /path/to/password-file";
    ui.mouse_disabled = true;
  };
  accounts = [
    {
      jidFile = config.sops.secrets.kage-jid.path;
      passwordFile = config.sops.secrets.kage-password.path;
    }
  ];
};
```

## Optional programs

kage uses these when they're installed, and works without them:

| Program | For |
| --- | --- |
| `gpg` | [GPG encryption](https://jim-ww.github.io/kage/encryption.html.md#gpg) |
| `notify-send` (libnotify) | desktop notifications |
| `wl-clipboard` or `xclip` | pasting pictures into a chat |
| `mpv` | showing the other side's video in a call |
| `ffmpeg` | your camera in a call |
| `gpu-screen-recorder` or `wf-recorder` | sharing your screen (see [`calls.screen_recorder`](https://jim-ww.github.io/kage/config.html.md#calls.screen_recorder)) |
| PipeWire | sharing your desktop's sound with your screen |
