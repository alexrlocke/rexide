{
  description = "rexide: a fast, configurable fuzzy picker for Rex";

  inputs = {
    # the revision neorex pins: it has Go 1.27
    nixpkgs.url = "github:NixOS/nixpkgs/1d060086d60cb76a40cf37109f979d88a5bd6396";
  };

  outputs = { self, nixpkgs, ... }:
    let
      # nixpkgs unstable has dropped x86_64-darwin; Intel Macs use the release binaries
      systems = [ "x86_64-linux" "aarch64-linux" "aarch64-darwin" ];
      forAllSystems = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      # one version, kept in version.lua; a Go test checks that the binary agrees
      version = builtins.head
        (builtins.match ".*\nreturn \"([^\"]+)\".*" (builtins.readFile ./lua/rexide/picker/version.lua));

      # the source without build outputs, caches and editor files
      src = pkgs: pkgs.lib.fileset.toSource {
        root = ./.;
        fileset = pkgs.lib.fileset.unions [
          ./Makefile ./LICENSE ./go.mod ./go.sum ./cmd ./internal ./lua ./nvim ./vim ./test ./skills ./licenses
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
          ldflags = [ "-s" "-w" ];
          # the flake's checks run the tests; installing doesn't wait for them
          doCheck = false;
          nativeCheckInputs = [ pkgs.ripgrep pkgs.bat pkgs.git ];
          checkPhase = ''
            runHook preCheck
            HOME=$TMPDIR go test ./internal/... ./cmd/...
            runHook postCheck
          '';
          postInstall = ''
            make install-share PREFIX=$out
            # rg lists files and greps, bat colours previews; find, grep and
            # plain text are the fallbacks
            wrapProgram $out/bin/rexide --suffix PATH : ${pkgs.lib.makeBinPath [ pkgs.ripgrep pkgs.bat ]}
          '';
          meta = {
            description = "A fast, configurable fuzzy picker for Rex";
            homepage = "https://github.com/alexrlocke/rexide";
            license = pkgs.lib.licenses.mit;
            mainProgram = "rexide";
            platforms = systems;
          };
        };
    in
    {
      packages = forAllSystems (pkgs: { default = package pkgs; });

      # `nix flake check`: builds the package and runs the Go tests
      checks = forAllSystems (pkgs: {
        default = self.packages.${pkgs.stdenv.hostPlatform.system}.default.overrideAttrs { doCheck = true; };
      });

      # adds pkgs.rexide; uses this flake's build so the user's nixpkgs
      # doesn't need Go 1.27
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
