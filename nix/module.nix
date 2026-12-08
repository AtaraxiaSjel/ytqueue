{ self }:
{ lib, ... }:
{
  options.services.ytqueue.enable = lib.mkEnableOption "ytqueue";
}
