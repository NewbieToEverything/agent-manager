import { execFileSync } from "node:child_process";

export default function (cmd: any) {
  cmd.hooks({
    onSessionStart: (info: any) => {
      execFileSync("AGENT_MANAGER_EXE", ["track-conversation", "--tool", "AGENT_MANAGER_CLI", "--spawned", "--id", info.sessionId], { stdio: ["ignore", "ignore", "pipe"] });
    },
  });
}
