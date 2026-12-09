{ self }:
{
  config,
  lib,
  pkgs,
  utils,
  ...
}:

let
  cfg = config.services.ytqueue;

  queueArgs = lib.concatMap (queue: [
    "--queue"
    "${queue.id}:${queue.label}"
  ]) (lib.mapAttrsToList (id: label: { inherit id label; }) cfg.queues);

  credentialPath = "/run/credentials/ytqueue.service/ext_token";

  execArgs = [
    (lib.getExe cfg.package)
    "--addr"
    "${cfg.address}:${toString cfg.port}"
    "--db"
    "/var/lib/ytqueue/ytqueue.db"
    "--recent-limit"
    (toString cfg.recentLimit)
  ]
  ++ queueArgs
  ++ lib.optionals (cfg.extTokenFile != null) [
    "--ext-token-file"
    credentialPath
  ];
in
{
  options.services.ytqueue = {
    enable = lib.mkEnableOption "ytqueue";

    package = lib.mkOption {
      type = lib.types.package;
      default = self.packages.${pkgs.stdenv.hostPlatform.system}.default;
      defaultText = lib.literalExpression "self.packages.\${pkgs.stdenv.hostPlatform.system}.default";
      description = "The ytqueue package to run.";
    };

    user = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        User under which the service runs. The user must already exist; the
        module does not create it.

        When null (default), systemd allocates a dynamic user and group. Setting
        this option, or {option}`group`, disables `DynamicUser`.
      '';
    };

    group = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        Group under which the service runs. The group must already exist; the
        module does not create it.

        Requires {option}`user`. When null while {option}`user` is set, the
        user's primary group is used.
      '';
    };

    address = lib.mkOption {
      type = lib.types.str;
      default = "127.0.0.1";
      description = ''
        Address the HTTP server listens on. The value is joined with
        {option}`port` as `address:port`, so IPv6 addresses need brackets.
      '';
    };

    port = lib.mkOption {
      type = lib.types.port;
      default = 8080;
      description = "Port the HTTP server listens on.";
    };

    queues = lib.mkOption {
      type = lib.types.attrsOf lib.types.str;
      default = {
        sender = "Sender";
        viewer = "Viewer";
      };
      description = "Queues as an attribute set of queue id to display label.";
    };

    recentLimit = lib.mkOption {
      type = lib.types.ints.unsigned;
      default = 20;
      description = "Number of recently watched items kept visible.";
    };

    extTokenFile = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        Path to a file containing the extension API token. It is loaded as a
        systemd credential, so the value must be a string, not a Nix path
        literal, and the file never enters the Nix store.
      '';
    };

    environmentFile = lib.mkOption {
      type = lib.types.nullOr lib.types.str;
      default = null;
      description = ''
        Optional systemd EnvironmentFile path, for example one that provides
        `EXT_TOKEN`. A credential file set through {option}`extTokenFile` wins.
      '';
    };
  };

  config = lib.mkIf cfg.enable {
    assertions = [
      {
        assertion = cfg.group == null || cfg.user != null;
        message = "services.ytqueue.group requires services.ytqueue.user to be set, otherwise the service would run as root.";
      }
    ];

    systemd.services.ytqueue = {
      description = "ytqueue";
      wantedBy = [ "multi-user.target" ];
      wants = [ "network-online.target" ];
      after = [ "network-online.target" ];

      serviceConfig = {
        ExecStart = utils.escapeSystemdExecArgs execArgs;

        DynamicUser = cfg.user == null;
        StateDirectory = "ytqueue";
        Restart = "on-failure";
        UMask = "0077";

        NoNewPrivileges = true;
        PrivateTmp = true;
        ProtectSystem = "strict";
        ProtectHome = true;
        ProtectKernelTunables = true;
        ProtectKernelModules = true;
        ProtectControlGroups = true;
        RestrictAddressFamilies = [
          "AF_INET"
          "AF_INET6"
        ];
        RestrictNamespaces = true;
        LockPersonality = true;
        SystemCallArchitectures = "native";
      }
      // lib.optionalAttrs (cfg.user != null) {
        User = cfg.user;
      }
      // lib.optionalAttrs (cfg.group != null) {
        Group = cfg.group;
      }
      // lib.optionalAttrs (cfg.extTokenFile != null) {
        LoadCredential = [ "ext_token:${cfg.extTokenFile}" ];
      }
      // lib.optionalAttrs (cfg.environmentFile != null) {
        EnvironmentFile = cfg.environmentFile;
      };
    };
  };
}
