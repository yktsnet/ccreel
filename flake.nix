{
  description = "Share Claude Code session history across machines, pick one in fzf, and resume it";

  inputs.nixpkgs.url = "github:NixOS/nixpkgs/nixos-unstable";

  outputs = { self, nixpkgs }:
    let
      systems = [ "x86_64-linux" "aarch64-linux" "x86_64-darwin" "aarch64-darwin" ];
      forEach = f: nixpkgs.lib.genAttrs systems (system: f nixpkgs.legacyPackages.${system});
      ccreel = pkgs: pkgs.buildGoModule {
        pname = "ccreel";
        version = "0.1.0";
        src = ./.;
        # Only the standard library is used, so there is nothing to vendor
        vendorHash = null;
        subPackages = [ "cmd/ccreel" ];
        nativeBuildInputs = [ pkgs.makeWrapper ];
        # Tools called as external commands. PATH is sparse when started by a timer, so supply them.
        # Appended at the end so the user's PATH takes precedence
        postInstall = ''
          wrapProgram $out/bin/ccreel --suffix PATH : ${pkgs.lib.makeBinPath [ pkgs.fzf pkgs.ripgrep pkgs.rsync pkgs.openssh pkgs.sqlite ]}
          install -Dm644 skills/ccreel/SKILL.md $out/share/ccreel/skills/ccreel/SKILL.md
        '';
        # Tests drive a temp-directory hub with rsync and sh, so run them outside the sandbox (CI)
        doCheck = false;
      };
    in
    {
      packages = forEach (pkgs: { default = ccreel pkgs; });
    };
}
