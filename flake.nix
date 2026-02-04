{
  description = "MediaChef - A CLI application built with Cobra";

  inputs = {
    nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";
    flake-utils.url = "github:numtide/flake-utils";
  };

  outputs = { self, nixpkgs, flake-utils }:
    flake-utils.lib.eachDefaultSystem (system:
      let
        pkgs = nixpkgs.legacyPackages.${system};
      in
      {
        devShells.default = pkgs.mkShell {
          buildInputs = with pkgs; [
            go
            gopls
            gotools
            go-tools
            ffmpeg
          ];

          shellHook = ''
            echo "MediaChef development environment"
            echo "Go version: $(go version)"
            echo ""
            echo "Run 'go run main.go scan -p ~/foo -p ~/bar' to test the CLI"
          '';
        };

        packages.default = pkgs.buildGoModule {
          pname = "MediaChef";
          version = "0.1.0";
          src = ./.;
          vendorHash = null;
        };
      }
    );
}
