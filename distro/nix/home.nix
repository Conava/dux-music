{
  config,
  lib,
  ...
}@args:
let
  cfg = config.programs.dux-music;
in
{
  imports = [ (import ./options.nix args) ];

  config = lib.mkIf cfg.enable {
    home.packages = [ cfg.package ];
  };
}
