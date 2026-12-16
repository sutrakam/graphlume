{
  # GraphLume as a Nix flake: the release binaries, checked against the
  # hashes in packaging/nix/sources.json (written for each release by
  # scripts/release/render-nix.py from its SHA256SUMS).
  #
  #   nix run github:sutrakam/graphlume -- version
  #   nix profile install github:sutrakam/graphlume
  description = "Compiler-proven code intelligence for AI coding agents";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      sources = builtins.fromJSON (builtins.readFile ./packaging/nix/sources.json);
      systems = builtins.attrNames sources.platforms;
      forAll = f: nixpkgs.lib.genAttrs systems (system: f system nixpkgs.legacyPackages.${system});
    in
    {
      packages = forAll (system: pkgs:
        let platform = sources.platforms.${system}; in
        rec {
          graphlume = pkgs.stdenvNoCC.mkDerivation {
            pname = "graphlume";
            version = sources.version;
            src = pkgs.fetchurl { url = platform.url; hash = platform.hash; };
            sourceRoot = ".";
            dontConfigure = true;
            dontBuild = true;
            installPhase = ''
              runHook preInstall
              install -Dm755 graphlume $out/bin/graphlume
              ln -s graphlume $out/bin/gl
              install -Dm644 -t $out/share/man/man1 man/*.1
              runHook postInstall
            '';
            meta = {
              description = "Compiler-proven code intelligence for AI coding agents";
              homepage = "https://github.com/sutrakam/graphlume";
              license = pkgs.lib.licenses.asl20;
              mainProgram = "graphlume";
              platforms = systems;
              sourceProvenance = [ pkgs.lib.sourceTypes.binaryNativeCode ];
            };
          };
          default = graphlume;
        });

      apps = forAll (system: pkgs: {
        default = { type = "app"; program = "${self.packages.${system}.default}/bin/graphlume"; };
      });
    };
}
