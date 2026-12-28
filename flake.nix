{
  description = "A lightweight, keyboard-first Matrix TUI client built in Go";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      inherit (nixpkgs) lib;
      forAllSystems = lib.genAttrs lib.systems.flakeExposed;
    in {
      packages = forAllSystems (system:
        let
          pkgs = import nixpkgs { inherit system; };
        in {
          mxtui = pkgs.buildGoModule {
            pname = "mxtui";
            version = "unstable-${self.shortRev or self.dirtyShortRev or "dev"}";

            src = lib.cleanSource self;
            # Changes with go.mod and go.sum: .github/workflows/nix.yml prints the new hash
            vendorHash = "sha256-Rv3ZkXwPGg3n8IRlzeb2BD3op5NAI5MYRRyYa81oBIk=";

            proxyVendor = true;

            env.CGO_ENABLED = 0;
            tags = [ "goolm" ];
            ldflags = [ "-s" "-w" ];

            postInstall = ''
              mv $out/bin/MxTUI $out/bin/mxtui
            '';

            meta = with lib; {
              description = "A lightweight, keyboard-first Matrix TUI client";
              homepage = "https://github.com/MattiaPun/MxTUI";
              license = licenses.mit;
              mainProgram = "mxtui";
            };
          };

          default = self.packages.${system}.mxtui;
        });

      devShells = forAllSystems (system:
        let
          pkgs = import nixpkgs { inherit system; };
        in {
          default = pkgs.mkShell {
            inputsFrom = [ self.packages.${system}.mxtui ];

            nativeBuildInputs = with pkgs; [
              go
              gopls
              go-tools
            ];
          };
        });
    };
}
