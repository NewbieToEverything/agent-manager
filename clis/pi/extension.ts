import { execFileSync } from "node:child_process";

export default function (pi: any) {
  for (const event of ["AGENT_MANAGER_EVENT"]) {
    pi.on(event, (_event: any, ctx: any) => {
      if (!ctx.hasUI) return;
      execFileSync("AGENT_MANAGER_EXE", ["track-conversation", ...["AGENT_MANAGER_FLAG"], "--id", ctx.sessionManager.getSessionId()], { stdio: ["ignore", "ignore", "pipe"] });
    });
  }
}
