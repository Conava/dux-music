{
  self,
  pkgs,
  ...
}:
pkgs.testers.runNixOSTest {
  name = "dux-music-nixos-module";

  nodes.machine = {
    imports = [
      self.nixosModules.dux-music
    ];

    users.users.duxlabs = {
      isNormalUser = true;
      extraGroups = [ "wheel" ];
    };

    programs.dux-music.enable = true;

    system.stateVersion = "25.11";
  };

  testScript = ''
    machine.wait_for_unit("multi-user.target")

    machine.succeed("command -v dmusic")
    machine.succeed("su -- duxlabs -c 'dmusic version'")
    machine.succeed("grep -q QT_PLUGIN_PATH $(command -v dmusic)")
    machine.succeed("grep -q NIXPKGS_QT6_QML_IMPORT_PATH $(command -v dmusic)")
    out = machine.succeed("su -- duxlabs -c 'dmusic qs --help 2>&1'")
    t.assertIn("Loaded runtime library", out)
    machine.succeed("test -f /run/current-system/sw/share/applications/io.github.conava.DuxMusic.desktop")
    machine.succeed("grep -q '^Exec=/nix/store/.*/bin/dmusic open' /run/current-system/sw/share/applications/io.github.conava.DuxMusic.desktop")
    machine.succeed("test -f /run/current-system/sw/share/icons/hicolor/scalable/apps/dev.duxlabs.music.svg")
    machine.succeed("test -f /run/current-system/sw/share/metainfo/io.github.conava.DuxMusic.metainfo.xml")
    machine.succeed("test -f /run/current-system/sw/share/bash-completion/completions/dmusic.bash")
  '';
}
