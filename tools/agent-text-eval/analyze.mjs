import fs from "node:fs";
import path from "node:path";

const ROOT = process.env.ROOT || "/tmp/agent-text-eval";
const tasks = ["T1", "T2"];
const arms = ["A", "B", "C"];
const reps = [1, 2, 3];

function readJSON(p, fallback = null) {
  try { return JSON.parse(fs.readFileSync(p, "utf8")); } catch { return fallback; }
}

function median(xs) {
  const s = [...xs].sort((a, b) => a - b);
  const n = s.length;
  return n % 2 ? s[(n - 1) / 2] : (s[n / 2 - 1] + s[n / 2]) / 2;
}

// Tool paths and shell commands, for the "which docs were actually opened" audit.
function auditRun(file) {
  const lines = fs.readFileSync(file, "utf8").split("\n").filter(Boolean);
  const opened = new Set();
  const docRefs = new Set();
  const commands = [];
  let input = 0, output = 0, cost = 0, toolCalls = 0;
  for (const line of lines) {
    let ev;
    try { ev = JSON.parse(line); } catch { continue; }
    if (ev.type === "tool_use") {
      toolCalls++;
      const st = ev.part?.state?.input || {};
      if (typeof st.path === "string") opened.add(st.path);
      if (typeof st.command === "string") {
        commands.push(st.command);
        if (/\.md\b|(?:^|[\s/])docs\//.test(st.command)) {
          for (const line of st.command.split("\n")) {
            if (/\.md\b|(?:^|[\s/])docs\//.test(line)) docRefs.add(line.trim());
          }
        }
      }
    }
    if (ev.type === "step_finish") {
      input += ev.part?.tokens?.input || 0;
      output += ev.part?.tokens?.output || 0;
      cost += ev.part?.cost || 0;
    }
  }
  // Only paths inside the snapshot count; anything else is a leak.
  const dir = path.dirname(file);
  const snapshot = path.join(ROOT, "snapshots");
  const leaks = [...opened].filter((p) => p.startsWith("/") && !p.startsWith(snapshot) && !p.startsWith("/tmp/agent-text-eval/snapshots"));
  const docs = [...opened].filter((p) => /\.md$/i.test(p) && !/THIRD-PARTY/.test(p));
  return { docs, docRefs: [...docRefs], leaks, commands: commands.length, toolCalls, input, output, cost };
}

const out = { frozen: "PRE-REGISTRATION.md", generated: new Date().toISOString(), tasks: {}, runs: [] };

for (const task of tasks) {
  out.tasks[task] = {};
  for (const arm of arms) {
    const scores = [];
    for (const rep of reps) {
      const dir = path.join(ROOT, "logs", `${task}-${arm}-${rep}`);
      const grade = readJSON(path.join(dir, "grade.json"));
      if (!grade) continue;
      const auto = task === "T1"
        ? grade.probe * 6 + grade.existing * 2 + grade.lint_build * 2
        : grade.probe * 6 + grade.existing * 2 + grade.vet * 2;
      const judge = readJSON(path.join(dir, "judge.json"));
      const judge10 = judge ? (judge.correctness + judge.minimality + judge.tests) : null;
      const composite = judge10 == null ? auto : 0.6 * auto + 0.4 * judge10;
      const audit = auditRun(path.join(dir, "run.json"));
      const run = {
        task, arm, rep, auto, judge10, composite,
        probe: grade.probe, existing: grade.existing, lint_build: grade.lint_build, vet: grade.vet,
        docsOpened: [...new Set(audit.docs)].sort(),
        docRefs: audit.docRefs,
        leaks: [...new Set(audit.leaks)].sort(),
        toolCalls: audit.toolCalls, inputTokens: audit.input, outputTokens: audit.output, costUsd: audit.cost,
        diffBytes: fs.existsSync(path.join(dir, "diff.patch")) ? fs.statSync(path.join(dir, "diff.patch")).size : 0,
      };
      out.runs.push(run);
      scores.push(composite);
    }
    out.tasks[task][arm] = { n: scores.length, median: median(scores), scores };
  }
  const a = out.tasks[task].A.median, b = out.tasks[task].B.median, c = out.tasks[task].C.median;
  out.tasks[task].delta = { "A-B": +(a - b).toFixed(2), "B-C": +(b - c).toFixed(2) };
  const allProbe = out.runs.filter((r) => r.task === task).map((r) => r.probe);
  out.tasks[task].informative = new Set(allProbe).size > 1;
}

out.aggregate = {};
for (const task of tasks) {
  for (const arm of arms) {
    const rs = out.runs.filter((r) => r.task === task && r.arm === arm);
    const mean = (xs) => xs.reduce((a, b) => a + b, 0) / (xs.length || 1);
    out.aggregate[`${task}-${arm}`] = {
      runs: rs.length,
      inputTokensMean: Math.round(mean(rs.map((r) => r.inputTokens))),
      costUsdMean: +mean(rs.map((r) => r.costUsd)).toFixed(5),
      docRefRuns: rs.filter((r) => r.docRefs.length > 0).length,
      leakRuns: rs.filter((r) => r.leaks.length > 0).length,
      diffBytesMean: Math.round(mean(rs.map((r) => r.diffBytes))),
    };
  }
}
fs.writeFileSync(path.join(ROOT, "results", "summary.json"), JSON.stringify(out, null, 2));
console.log(JSON.stringify({ tasks: out.tasks, aggregate: out.aggregate, runs: out.runs.map((r) => ({ t: r.task, a: r.arm, r: r.rep, auto: r.auto, judge: r.judge10, docRefs: r.docRefs.length, leak: r.leaks.length })) }, null, 2));
