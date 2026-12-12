{
  pkgs ? (
    let
      inherit (builtins) fetchTree fromJSON readFile;
      inherit ((fromJSON (readFile ./flake.lock)).nodes) nixpkgs gomod2nix;
    in
    import (fetchTree nixpkgs.locked) {
      overlays = [
        (import "${fetchTree gomod2nix.locked}/overlay.nix")
      ];
    }
  ),
  buildGoApplication ? pkgs.buildGoApplication,
}:

buildGoApplication {
  pname = "chelly";
  version = "0.0.1";
  pwd = ./.;
  src = pkgs.lib.fileset.toSource {
    root = ./.;
    fileset = pkgs.lib.fileset.fileFilter (
      file:
      (file.hasExt "go" && !pkgs.lib.hasSuffix "_test.go" file.name)
      # go:embed reads the handoff scripts at build time.
      || file.hasExt "sh"
      || builtins.elem file.name [
        "go.mod"
        "go.sum"
      ]
    ) ./.;
  };

  nativeBuildInputs = [
    pkgs.installShellFiles
  ];

  postInstall = ''
    installShellCompletion --cmd chelly \
      --bash <($out/bin/chelly completion bash) \
      --fish <($out/bin/chelly completion fish) \
      --zsh <($out/bin/chelly completion zsh)
  '';

  meta = {
    mainProgram = "chelly";
  };
}
