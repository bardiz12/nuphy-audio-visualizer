{
  description = "Go HID bridge and PipeWire audio-reactive backlight visualizer for NuPhy S4 keyboards (Node 75 LP, Air75 V3, etc.)";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
  };

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAllSystems (pkgs: rec {
        nuphy-audio-visualizer = pkgs.buildGoModule {
          pname = "nuphy-audio-visualizer";
          version = "0.1.0";
          src = self;
          vendorHash = null;

          nativeBuildInputs = [ pkgs.makeWrapper ];

          postInstall = ''
            wrapProgram $out/bin/nuphy-audio-visualizer \
              --prefix PATH : ${pkgs.lib.makeBinPath [ pkgs.pulseaudio ]}
          '';

          meta = with pkgs.lib; {
            description = "Pure-Go HID bridge and PipeWire audio-reactive backlight visualizer for NuPhy S4 keyboards";
            homepage = "https://github.com/bardiz12/nuphy-audio-visualizer";
            license = licenses.mit;
            platforms = platforms.linux;
            mainProgram = "nuphy-audio-visualizer";
          };
        };

        default = nuphy-audio-visualizer;
      });

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = with pkgs; [
            go
            pulseaudio
          ];
        };
      });
    };
}
