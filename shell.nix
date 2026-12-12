{ pkgs ? import <nixpkgs> {} }:
pkgs.mkShell {
  packages = with pkgs; [
    go
    nodejs_24
    jdk17
    android-tools
  ];
}
