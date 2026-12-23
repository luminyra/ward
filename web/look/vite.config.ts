import path from "node:path";

import { mergeConfig } from "vite";

import base from "../vite.config.ts";
import { mock } from "./mock.ts";

// The console on made-up data, for looking at it: pnpm look
const root = path.resolve(process.env.LOOK_ROOT ?? path.join(import.meta.dirname, ".."));

export default mergeConfig(base, {
  root,
  plugins: [mock()],
  resolve: { alias: { "@": path.join(root, "src") } },
  server: { host: "127.0.0.1", strictPort: true, proxy: {}, fs: { strict: false } },
  // Under names of one domain, such as a.look.test, the console and the login
  // pages share the look: map them to this machine to see it.
  preview: { host: "127.0.0.1", strictPort: true, allowedHosts: [".look.test"] },
});
