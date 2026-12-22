{
  alsa-lib,
  alsa-plugins,
  buildGoModule,
  ffmpeg-headless,
  flac,
  lib,
  libogg,
  libvorbis,
  makeWrapper,
  libmpg123,
  pipewire,
  pkg-config,
  stdenv,
  symlinkJoin,
  version ? "dev",
  versionCheckHook,
  yt-dlp,
}:

let
  # The audio backend talks to ALSA, and on PipeWire/PulseAudio systems the
  # host's /etc/alsa/conf.d routes the default device through a plugin named
  # by bare filename ("libasound_module_pcm_pipewire.so"). Nix's libasound only
  # searches its own store path for plugins, so on non-NixOS hosts that lookup
  # fails and cliamp plays into silence. Ship both plugins and point libasound
  # at them.
  alsaPluginDir = symlinkJoin {
    name = "cliamp-alsa-plugins";
    paths = [
      "${alsa-plugins}/lib/alsa-lib"
      "${pipewire}/lib/alsa-lib"
    ];
  };
in

buildGoModule {
  pname = "cliamp";
  inherit version;

  # Leave out the local media, scratch data and secrets that sit in a working
  # tree. A flake copies only the files that git tracks, but callPackage on a
  # checkout copies the whole directory.
  src =
    let
      root = toString ../.;
      excluded = map (name: "${root}/${name}") [
        ".claude"
        ".env"
        "config.backup.toml"
        "mp3"
        "navdata"
      ];
    in
    lib.cleanSourceWith {
      src = lib.cleanSource ../.;
      filter = path: _type: !(builtins.elem path excluded);
    };
  vendorHash = "sha256-XGSrvS/o8JsRpO4Ruhpf/XMBnNKL4d5Z1ayZmbv1Neo=";

  nativeBuildInputs = [
    makeWrapper
    pkg-config
  ];

  doInstallCheck = true;
  nativeInstallCheckInputs = [ versionCheckHook ];

  buildInputs = [
    flac
    libogg
    libvorbis
    libmpg123
  ]
  ++ lib.optionals stdenv.hostPlatform.isLinux [
    alsa-lib
  ];
  # On darwin the CoreAudio/MediaPlayer/AppKit frameworks referenced by the
  # cgo files come from the Apple SDK that stdenv provides by default.

  # macOS limits Unix socket paths to 104 bytes. Keep the temporary build
  # directory short so IPC tests can bind their sockets successfully.
  preCheck = lib.optionalString stdenv.hostPlatform.isDarwin ''
    export TMPDIR="$(mktemp -d /tmp/cliamp-XXXXXX)"
  '';

  ldflags = [
    "-s"
    "-w"
    "-X=main.version=${version}"
  ];

  # Many provider tests stand up an httptest server on loopback. The darwin
  # build sandbox denies that by default, so the check phase dies with
  # "bind: operation not permitted". This is the standard nixpkgs opt-in for
  # tests that need loopback; it has no effect on Linux.
  __darwinAllowLocalNetworking = true;

  postInstall = ''
    wrapProgram "$out/bin/cliamp" \
      --prefix PATH : ${lib.makeBinPath [
        ffmpeg-headless
        yt-dlp
      ]} \
      ${lib.optionalString stdenv.hostPlatform.isLinux "--set-default ALSA_PLUGIN_DIR ${alsaPluginDir}"}
  ''
  + lib.optionalString stdenv.hostPlatform.isLinux ''
    install -Dm644 Cliamp.png "$out/share/icons/hicolor/512x512/apps/cliamp.png"
    install -Dm644 cliamp.desktop "$out/share/applications/cliamp.desktop"
  '';

  meta = {
    description = "Retro terminal music player inspired by Winamp";
    homepage = "https://github.com/bjarneo/cliamp";
    # The source code is under MIT. The binary contains go-librespot, so the
    # GPL-3.0 applies to it as a whole.
    license = with lib.licenses; [
      mit
      gpl3Only
    ];
    mainProgram = "cliamp";
    platforms = lib.platforms.linux ++ lib.platforms.darwin;
  };
}
