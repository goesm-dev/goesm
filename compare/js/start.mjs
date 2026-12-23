// Measures how long a new process takes to the first result: importing the
// bundle that build.mjs made and running the workload, or the part of it
// that lib.first is, once. Prints the median of the runs on both sides.
//
//   node start.mjs [-runs 15] [pkg...]

import { execFileSync } from "node:child_process";
import { fileURLToPath, pathToFileURL } from "node:url";
import { LIBS } from "./libs.mjs";

const argv = process.argv.slice(2);
if (argv[0] === "-measure") {
  const lib = LIBS.find((l) => l.name === argv[1]);
  lib.setup?.();
  const t0 = performance.now();
  const m = await import(pathToFileURL(argv[2]).href);
  const t1 = performance.now();
  await lib.setupModule?.(m);
  await (lib.first ?? lib.run)(m);
  console.log(JSON.stringify([t1 - t0, performance.now() - t1]));
  process.exit();
}

let runs = 15;
if (argv[0] === "-runs") runs = +argv.splice(0, 2)[1];
const libs = LIBS.filter((l) => !argv.length || argv.includes(l.pkg) || argv.includes(l.name));
const self = fileURLToPath(import.meta.url);
const median = (a) => a.sort((x, y) => x - y)[a.length >> 1].toFixed(1);
for (const lib of libs) {
  const sides = { go: [], js: [] };
  for (let i = 0; i < runs; i++) {
    for (const side of ["go", "js"]) {
      const file = fileURLToPath(new URL(`../out/${side}/${side === "go" ? lib.pkg : lib.impl}.js`, import.meta.url));
      sides[side].push(JSON.parse(execFileSync(process.execPath, [self, "-measure", lib.name, file], { encoding: "utf8" })));
    }
  }
  const text = (s) => `${median(s.map((t) => t[0] + t[1]))} ms (import ${median(s.map((t) => t[0]))}, first run ${median(s.map((t) => t[1]))})`;
  console.log(`${lib.name}: goesm ${text(sides.go)}, JS ${text(sides.js)}`);
}
