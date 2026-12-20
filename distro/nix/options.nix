{
  config,
  lib,
  duxMusicPkgs,
  ...
}:
let
  inherit (lib) types;
in
{
  options.programs.dux-music = {
    enable = lib.mkEnableOption "Dux Music";

    package = lib.mkOption {
      type = types.package;
      default = duxMusicPkgs.dux-music.override {
        duxQtRuntime = config.programs.dux-music.duxQtRuntime.package;
      };
      defaultText = lib.literalExpression "duxMusicPkgs.dux-music.override { duxQtRuntime = config.programs.dux-music.duxQtRuntime.package; }";
      description = "The Dux Music package to use (defaults to be built from source against duxQtRuntime.package)";
    };

    duxQtRuntime = {
      package = lib.mkPackageOption duxMusicPkgs "dux-qt-runtime" {
        extraDescription = "The Quickshell runtime library embedded in the dmusic package (defaults to the pinned dux-qt-runtime flake input, built against this system's nixpkgs).";
      };
    };
  };
}
