{
  description = "rexide: a fast, configurable fuzzy picker for Rex";

  inputs = {
    # the revision neorex pins: it has Go 1.27
    nixpkgs.url = "github:NixOS/nixpkgs/1d060086d60cb76a40cf37109f979d88a5bd6396";
  };

  outputs = { self, nixpkgs, ... }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      version = "0.1.0";

      # the source without build outputs, caches and editor files
      src = pkgs: pkgs.lib.fileset.toSource {
        root = ./.;
        fileset = pkgs.lib.fileset.unions [
          ./go.mod ./go.sum ./cmd ./internal ./lua ./nvim ./vim ./test ./skills ./licenses
        ];
      };

      package = pkgs:
        let
          buildGoModule = pkgs.buildGoModule.override { go = pkgs.go_1_27; };
        in
        buildGoModule {
          pname = "rexide";
          inherit version;
          src = src pkgs;
          vendorHash = "sha256-vP1KUfvFgw61N7Ds+PemtNmlLsLf5vlVHzSD3aFoYCA=";
          subPackages = [ "cmd/rexide" ];
          nativeBuildInputs = [ pkgs.makeWrapper ];
          # the version the block checks the server against
          ldflags = [ "-s" "-w" "-X github.com/alexrlocke/rexide/internal/server.Version=${version}" ];
          nativeCheckInputs = [ pkgs.ripgrep pkgs.bat pkgs.git ];
          checkPhase = ''
            runHook preCheck
            HOME=$TMPDIR go test ./internal/... ./cmd/...
            runHook postCheck
          '';
          postInstall = ''
            mkdir -p $out/share/rexide
            # the Rex config side and the block (require("rexide.picker"))
            cp -r lua $out/share/rexide/lua
            echo 'return "${version}"' > $out/share/rexide/lua/rexide/picker/version.lua
            # the editor plugins, and the agent skill
            mkdir -p $out/share/rexide/nvim $out/share/rexide/vim
            cp -r nvim/lua $out/share/rexide/nvim/lua
            cp -r vim/autoload vim/plugin $out/share/rexide/vim/
            cp -r skills $out/share/rexide/skills
            # the licences of the code that rexide adapts
            cp -r licenses $out/share/rexide/licenses
            # rg lists files and greps, bat colours previews; find, grep and
            # plain text are the fallbacks
            wrapProgram $out/bin/rexide --suffix PATH : ${pkgs.lib.makeBinPath [ pkgs.ripgrep pkgs.bat ]}
          '';
          meta = {
            description = "A fast, configurable fuzzy picker for Rex";
            mainProgram = "rexide";
            platforms = systems;
          };
        };
    in
    {
      packages = forAllSystems (pkgs: { default = package pkgs; });

      # `nix flake check`: builds and runs the Go tests
      checks = forAllSystems (pkgs: { default = self.packages.${pkgs.stdenv.hostPlatform.system}.default; });

      overlays.default = final: prev: {
        rexide = self.packages.${final.stdenv.hostPlatform.system}.default;
      };

      devShells = forAllSystems (pkgs: {
        default = pkgs.mkShell {
          packages = [ pkgs.go_1_27 pkgs.gotools pkgs.ripgrep pkgs.bat pkgs.neovim pkgs.vim ];
        };
      });
    };
}
