{
  self,
  pkgs,
  ...
}:
let
  homeManagerNixosModule =
    (fetchTarball {
      url = "https://github.com/nix-community/home-manager/archive/c03e4752899e55705dfa63979abd885c582a5c48.tar.gz";
      sha256 = "0c3jm12hgqns8wlgid5pfyg5qn39lsf7adv6wv5swjh54mhi3qj0";
    })
    + "/nixos";
in
pkgs.testers.runNixOSTest {
  name = "dux-music-home-manager-module";

  nodes.machine =
    { ... }:
    {
      imports = [ homeManagerNixosModule ];

      users.users.duxlabs = {
        isNormalUser = true;
        createHome = true;
        home = "/home/duxlabs";
        extraGroups = [ "wheel" ];
      };

      home-manager.useGlobalPkgs = true;
      home-manager.useUserPackages = true;

      home-manager.users.duxlabs =
        { ... }:
        {
          imports = [ self.homeModules.dux-music ];

          home.username = "duxlabs";
          home.homeDirectory = "/home/duxlabs";
          home.stateVersion = "25.11";

          programs.dux-music.enable = true;
        };

      system.stateVersion = "25.11";
    };

  testScript = ''
    machine.wait_for_unit("multi-user.target")

    machine.succeed("su -- duxlabs -c 'command -v dmusic'")
    machine.succeed("su -- duxlabs -c 'dmusic version'")
    machine.succeed("test -e /etc/profiles/per-user/duxlabs/bin/dmusic")
  '';
}
