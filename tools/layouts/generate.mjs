#!/usr/bin/env node
// Writes keyboard-layouts.json and keyboard-layouts.source from a checkout of the JetKVM firmware's
// UI layout tables. Run it through tools/layouts/layouts.sh (make layouts), which fetches the source.
//
//   generate.mjs <source-dir> <ref> <commit-sha> <out-dir>
//
// The data is built the way the firmware builds the file it serves at /static/keyboard-layouts.json
// (ui/tools/export_keyboard_layouts.mjs on jetkvm/kvm dev): layouts come from the registry in
// ui/src/keyboardLayouts.ts, entries that are not a single typeable character are dropped, characters
// are NFC-normalised, and each entry has the same fields. The only differences are the serialisation,
// which is sorted and one entry per line so that a firmware bump produces a reviewable diff, and
// the checks of ui/tools/keyboard_layouts.mjs, which fail the run instead of being left to CI.
import { mkdirSync, writeFileSync } from "node:fs";
import { join, resolve } from "node:path";
import { pathToFileURL } from "node:url";

import { install } from "./hooks.mjs";

const [sourceDir, ref, sha, outDir] = process.argv.slice(2);
if (!outDir || !/^[0-9a-f]{40}$/.test(sha ?? "")) {
  console.error("usage: generate.mjs <source-dir> <ref> <commit-sha> <out-dir>");
  process.exit(2);
}
if (Number(process.versions.node.split(".")[0]) < 24) {
  console.error(`node 24 or newer is required (found ${process.versions.node})`);
  process.exit(2);
}

const srcRoot = resolve(sourceDir, "ui", "src");
install(srcRoot);
const load = async name => import(pathToFileURL(join(srcRoot, name)).href);
const { keyboards } = await load("keyboardLayouts.ts");
const { keys } = await load("keyboardMappings.ts");

// Text is typed one code point at a time, so entries named after a key, such as "Enter" or
// "PrintScreen", are never looked up. Same test as isTypeable in ui/tools/keyboard_layouts.mjs.
function isTypeable(char) {
  const normalized = char.normalize("NFC");
  return String.fromCodePoint(normalized.codePointAt(0) ?? 0) === normalized;
}

const infoFields = new Set(["key", "shift", "altRight"]);
const comboFields = new Set([...infoFields, "deadKey", "accentKey"]);
const problems = [];
const notes = [];

const keyInfo = (info, where) => {
  if (!Object.hasOwn(keys, String(info.key))) problems.push(`${where} uses unknown key ${info.key}`);
  return {
    key: String(info.key),
    ...(info.shift && { shift: true }),
    ...(info.altRight && { altRight: true }),
  };
};

const layouts = {};
for (const layout of keyboards) {
  const iso = layout.isoCode;
  if (Object.hasOwn(layouts, iso)) problems.push(`${iso}: duplicate layout id`);
  const chars = {};
  for (const [char, combo] of Object.entries(layout.chars)) {
    if (!isTypeable(char)) continue;
    const norm = char.normalize("NFC");
    const where = `${iso}: ${JSON.stringify(char)}`;
    for (const [info, allowed] of [
      [combo, comboFields],
      [combo.accentKey, infoFields],
    ]) {
      for (const field of Object.keys(info ?? {})) {
        if (!allowed.has(field)) problems.push(`${where} has unknown field ${field}`);
      }
    }
    const entry = {
      ...keyInfo(combo, where),
      ...(combo.deadKey && { deadKey: true }),
      ...(combo.accentKey && { accentKey: keyInfo(combo.accentKey, `${where} accentKey`) }),
    };
    // Same as upstream, the later entry wins. It only matters when a table lists both a character
    // and its decomposed form, so say so rather than hide it.
    if (Object.hasOwn(chars, norm) && JSON.stringify(chars[norm]) !== JSON.stringify(entry)) {
      notes.push(`${iso}: ${JSON.stringify(norm)} is listed more than once with different keys, the last one wins`);
    }
    chars[norm] = entry;
  }
  layouts[iso] = chars;
}
if (problems.length) {
  console.error(`${problems.length} problem(s) in the firmware layout tables at ${ref}:`);
  for (const p of problems) console.error(`  ${p}`);
  process.exit(1);
}

// Layouts sorted by isoCode, characters by code point, one entry per line.
const byCodePoint = (a, b) => a.codePointAt(0) - b.codePointAt(0);
const lines = [];
for (const iso of Object.keys(layouts).sort()) {
  const chars = Object.keys(layouts[iso]).sort(byCodePoint);
  const body = chars.map(c => `    ${JSON.stringify(c)}: ${JSON.stringify(layouts[iso][c])}`);
  lines.push(`  ${JSON.stringify(iso)}: ${body.length ? `{\n${body.join(",\n")}\n  }` : "{}"}`);
}
const json = `{\n${lines.join(",\n")}\n}\n`;
JSON.parse(json); // never write a file that isn't JSON

mkdirSync(outDir, { recursive: true });
writeFileSync(join(outDir, "keyboard-layouts.json"), json);
writeFileSync(join(outDir, "keyboard-layouts.source"), `jetkvm/kvm ${ref} ${sha}\n`);

for (const n of notes) console.error(`note: ${n}`);
const used = new Set();
for (const chars of Object.values(layouts)) {
  for (const e of Object.values(chars)) {
    used.add(e.key);
    if (e.accentKey) used.add(e.accentKey.key);
  }
}
console.log(`${Object.keys(layouts).length} layouts (${keyboards.length} in the registry), ${used.size} distinct key names, from jetkvm/kvm ${ref} ${sha}`);
