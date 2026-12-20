{
  description = "Dux Music";

  nixConfig = {
    extra-substituters = [ "https://nix-cache.duxlabs.dev" ];
    extra-trusted-public-keys = [ "dux-1:lrBykuzHKu9F6WsCbK83C9/uOrfqUY1kflRZtrUcMF0=" ];
  };

  # Flakes don't fetch git submodules, so dux-qml-common and dux-qt-runtime are inputs.
  # Their locked revisions have to move together with the submodule bumps.
  inputs = {
    nixpkgs.url = "github:nixos/nixpkgs/nixos-unstable";
    dux-qml-common = {
      url = "github:duxlabs-dev/dux-qml-common";
      flake = false;
    };
    dux-qt-runtime = {
      url = "github:duxlabs-dev/dux-qt-runtime";
      inputs.nixpkgs.follows = "nixpkgs";
    };
  };

  outputs =
    {
      self,
      nixpkgs,
      dux-qml-common,
      dux-qt-runtime,
      ...
    }:
    let
      goModVersion =
        let
          content = builtins.readFile ./core/go.mod;
          lines = builtins.filter builtins.isString (builtins.split "\n" content);
          goLines = builtins.filter (l: builtins.match "go [0-9]+\\..*" l != null) lines;
          matched =
            if goLines != [ ] then builtins.match "go ([0-9]+)\\.([0-9]+).*" (builtins.head goLines) else null;
        in
        if matched != null then
          {
            major = builtins.elemAt matched 0;
            minor = builtins.elemAt matched 1;
          }
        else
          {
            major = "1";
            minor = "27";
          };
      goForPkgs = pkgs: pkgs.${"go_${goModVersion.major}_${goModVersion.minor}"};
      forEachLinuxSystem =
        fn:
        nixpkgs.lib.genAttrs [ "aarch64-linux" "x86_64-linux" ] (
          system: fn system nixpkgs.legacyPackages.${system}
        );

      duxQtRuntimeFor = pkgs: (dux-qt-runtime.overlays.default pkgs pkgs).dux-qt-runtime;

      mkModuleWithDuxPkgs =
        modulePath:
        args@{ pkgs, ... }:
        {
          imports = [
            (import modulePath (args // { duxMusicPkgs = buildDuxPkgs pkgs; }))
          ];
        };

      mkQmlImportPath =
        pkgs: qmlPkgs:
        pkgs.lib.concatStringsSep ":" (map (o: "${o}/${pkgs.qt6.qtbase.qtQmlPrefix}") qmlPkgs);

      mkQtPluginPath =
        pkgs: qtPkgs:
        pkgs.lib.concatStringsSep ":" (map (o: "${o}/${pkgs.qt6.qtbase.qtPluginPrefix}") qtPkgs);

      # QtQuick, Controls and the labs models come from qtdeclarative; qtsvg draws the
      # icons, qtimageformats decodes webp covers, qtwayland provides the Wayland platform plugin.
      qmlPkgs =
        pkgs: with pkgs.kdePackages; [
          qtdeclarative
          qtsvg
          qtimageformats
          qtwayland
        ];

      # Allows downstream modules to provide their own 'pkgs' (with overlays)
      # instead of being forced to use the flake's locked nixpkgs.
      mkDuxMusic =
        pkgs:
        let
          mkDate =
            longDate:
            pkgs.lib.concatStringsSep "-" [
              (builtins.substring 0 4 longDate)
              (builtins.substring 4 2 longDate)
              (builtins.substring 6 2 longDate)
            ];
          # Bump with each release tag; a flake source has no git history to describe.
          baseVersion = "0.1.0-beta1";
          version =
            let
              dateSuffix = "+date=" + mkDate (self.lastModifiedDate or "19700101");
              revSuffix = "_" + (self.shortRev or "dirty");
            in
            "${baseVersion}${dateSuffix}${revSuffix}";
        in
        pkgs.lib.makeOverridable (
          {
            extraQtPackages ? [ ],
            duxQtRuntime ? duxQtRuntimeFor pkgs,
            # Programs dmusic starts when it finds them. They go on PATH last,
            # so the ones a user has installed take precedence.
            withMpv ? true,
            withFfmpeg ? true,
            withYtDlp ? true,
            withDeno ? true,
            withPipewireTools ? true,
          }:
          (pkgs.buildGoModule.override { go = goForPkgs pkgs; }) (
            let
              qtPackages = (qmlPkgs pkgs) ++ extraQtPackages;
              runtimePrograms =
                pkgs.lib.optional withMpv pkgs.mpv
                ++ pkgs.lib.optional withFfmpeg pkgs.ffmpeg-headless
                ++ pkgs.lib.optional withYtDlp pkgs.yt-dlp
                ++ pkgs.lib.optional withDeno pkgs.deno
                ++ pkgs.lib.optionals withPipewireTools [
                  pkgs.pipewire
                  pkgs.wireplumber
                ]
                ++ [ pkgs.xdg-utils ];
            in
            {
              inherit version;
              pname = "dux-music";
              src = ./.;
              modRoot = "core";
              vendorHash = "sha256-8Jv5LadTb527mIB9z+C0N3SpVD1wVWB5uiu+UgbQSbM=";

              subPackages = [ "cmd/dmusic" ];

              tags = [
                "withshell"
                "withqtruntime"
              ];

              # Mirror `make -C core sync-shell`. The flake src excludes submodule
              # content, so the DCommon symlink is replaced with the pinned input.
              # The two links stand in for the submodules the license script reads.
              postPatch = ''
                rm -rf core/internal/shellembed/dist
                cp -r quickshell core/internal/shellembed/dist
                rm -f core/internal/shellembed/dist/DCommon
                cp -r ${dux-qml-common}/DCommon core/internal/shellembed/dist/DCommon
                chmod -R u+w core/internal/shellembed/dist/DCommon
                rm -rf core/internal/shellembed/dist/scripts \
                  core/internal/shellembed/dist/tests \
                  core/internal/shellembed/dist/.claude
                rm -f core/internal/shellembed/dist/.qmlls.ini

                rm -rf dux-qml-common dux-qt-runtime
                ln -s ${dux-qml-common} dux-qml-common
                ln -s ${dux-qt-runtime} dux-qt-runtime
              '';

              # embed the runtime library the same way make qtruntime does; buildGoModule copies preBuild
              # into the vendor derivation, which would make the vendorHash build depend on dux-qt-runtime
              preConfigure = ''
                install -Dm644 ${duxQtRuntime}/lib/libdux-qt-runtime.so.0 core/internal/qtruntimeembed/lib/libdux-qt-runtime.so.0
                sha256sum core/internal/qtruntimeembed/lib/libdux-qt-runtime.so.0 | cut -c1-16 > core/internal/qtruntimeembed/lib/.dankrev
              '';

              ldflags = [
                "-s"
                "-w"
                "-X main.Version=${version}"
                "-X main.BuildTime=${mkDate (self.lastModifiedDate or "19700101")}"
                "-X main.Commit=${self.shortRev or self.dirtyShortRev or "dirty"}"
              ];

              nativeBuildInputs = with pkgs; [
                installShellFiles
                makeWrapper
              ];

              # The script reads the repository layout and the vendored modules.
              postBuild = ''
                QTRUNTIME=1 bash $NIX_BUILD_TOP/$sourceRoot/scripts/third-party-licenses.sh > $NIX_BUILD_TOP/THIRD_PARTY_LICENSES
              '';

              postInstall = ''
                install -Dm644 ${./assets/io.github.conava.DuxMusic.desktop} \
                  $out/share/applications/io.github.conava.DuxMusic.desktop
                substituteInPlace $out/share/applications/io.github.conava.DuxMusic.desktop \
                  --replace-fail 'Exec=dmusic ' 'Exec='$out'/bin/dmusic '
                install -Dm644 ${./assets/dev.duxlabs.music.svg} \
                  $out/share/icons/hicolor/scalable/apps/dev.duxlabs.music.svg
                install -Dm644 ${./assets/io.github.conava.DuxMusic.metainfo.xml} \
                  $out/share/metainfo/io.github.conava.DuxMusic.metainfo.xml
                install -Dm644 ${./LICENSE} $out/share/licenses/dux-music/LICENSE
                install -Dm644 $NIX_BUILD_TOP/THIRD_PARTY_LICENSES $out/share/licenses/dux-music/THIRD_PARTY_LICENSES

                installShellCompletion --cmd dmusic \
                  --bash <($out/bin/dmusic completion bash) \
                  --fish <($out/bin/dmusic completion fish) \
                  --zsh <($out/bin/dmusic completion zsh)

                # suffix, not prefix: a player or yt-dlp the user installed wins over ours
                wrapProgram $out/bin/dmusic \
                  --prefix NIXPKGS_QT6_QML_IMPORT_PATH : "${mkQmlImportPath pkgs qtPackages}" \
                  --prefix QT_PLUGIN_PATH : "${mkQtPluginPath pkgs qtPackages}" \
                  --suffix PATH : "${pkgs.lib.makeBinPath runtimePrograms}"
              '';

              meta = {
                description = "Music player for Linux that plays local libraries and streams from Subsonic, Jellyfin and YouTube Music";
                homepage = "https://github.com/Conava/dux-music";
                license = pkgs.lib.licenses.mit;
                mainProgram = "dmusic";
                platforms = pkgs.lib.platforms.linux;
              };
            }
          )
        ) { };

      buildDuxPkgs = pkgs: {
        dux-music = mkDuxMusic pkgs;
        dux-qt-runtime = duxQtRuntimeFor pkgs;
      };
    in
    {
      packages = forEachLinuxSystem (
        system: pkgs: {
          dux-music = mkDuxMusic pkgs;
          default = self.packages.${system}.dux-music;
        }
      );

      overlays.default = final: _prev: {
        dux-music = mkDuxMusic final;
      };

      lib = { inherit mkDuxMusic buildDuxPkgs; };

      homeModules.dux-music = mkModuleWithDuxPkgs ./distro/nix/home.nix;

      homeModules.default = self.homeModules.dux-music;

      nixosModules.dux-music = mkModuleWithDuxPkgs ./distro/nix/nixos.nix;

      nixosModules.default = self.nixosModules.dux-music;

      devShells = forEachLinuxSystem (
        system: pkgs:
        let
          duxQtRuntime = duxQtRuntimeFor pkgs;
          devQmlPkgs = qmlPkgs pkgs;
        in
        {
          default = pkgs.mkShell {
            buildInputs = with pkgs; [
              (goForPkgs pkgs)
              gopls
              golangci-lint
              gnumake
              nodejs
              python3
              mpv
              ffmpeg

              nixd
              nil
            ];

            QML2_IMPORT_PATH = mkQmlImportPath pkgs devQmlPkgs;
            QT_PLUGIN_PATH = mkQtPluginPath pkgs devQmlPkgs;
            LD_LIBRARY_PATH = pkgs.lib.makeLibraryPath [ duxQtRuntime ];
            # The Makefile looks for the runtime with ldconfig, which doesn't see the store.
            QTRUNTIME = "0";
            QMLFORMAT = "${pkgs.kdePackages.qtdeclarative}/bin/qmlformat";
            QMLLINT = "${pkgs.kdePackages.qtdeclarative}/bin/qmllint";
          };
        }
      );

      formatter = forEachLinuxSystem (system: pkgs: pkgs.nixfmt-tree);

      nixosTests = forEachLinuxSystem (
        system: pkgs:
        import ./distro/nix/tests {
          inherit self pkgs;
        }
      );
    };
}
