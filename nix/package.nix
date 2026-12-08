{
  lib,
  buildGoModule,
}:

buildGoModule rec {
  pname = "ytqueue";
  version = "0.1.0";

  src = ../.;

  subPackages = [ "cmd/ytqueue" ];

  env.CGO_ENABLED = 0;

  vendorHash = "sha256-h49chNxOMzKUKN26Hf51eZjtfu7zIY0PRhI5w8XhDrQ=";

  ldflags = [
    "-s"
    "-w"
    "-X main.version=${version}"
  ];

  doCheck = true;

  # The default check phase only tests the installed subPackage; exercise the
  # whole module graph instead.
  checkPhase = ''
    runHook preCheck
    go test -vet=off ./...
    runHook postCheck
  '';

  meta = {
    description = "A self-hosted watch-later queue for sharing YouTube links";
    mainProgram = "ytqueue";
    platforms = lib.platforms.linux;
  };
}
