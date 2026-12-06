// Module hooks that let node load the firmware UI's TypeScript layout tables as they are, with no
// bundler and no npm install. Node strips the types itself, but the layout files import interfaces
// without `import type` and the registry imports through the UI's "@/" alias, so two things are
// missing (the hooks are synchronous and run on the main thread, via module.registerHooks):
//
//   - resolve: "@/x" and extensionless relative specifiers ("./en_US") map to x.ts. Resolution is
//     confined to the fetched source root.
//   - load: strip the types, then drop imports whose names are only used as types (which is what
//     tsc and vite do for TypeScript), so `import { KeyboardLayout } from "../keyboardLayouts"` does
//     not look for a runtime export that never existed.
import { existsSync, readFileSync, statSync } from "node:fs";
import { registerHooks, stripTypeScriptTypes } from "node:module";
import { dirname, join, resolve as resolvePath, sep } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";

let srcRoot;

// install must run before the first firmware module is imported.
export function install(root) {
  srcRoot = root;
  registerHooks({ resolve, load });
}

const inside = path => path === srcRoot || path.startsWith(srcRoot + sep);
const isFile = path => existsSync(path) && statSync(path).isFile();

function resolve(specifier, context, nextResolve) {
  let base;
  if (specifier.startsWith("@/")) {
    base = join(srcRoot, specifier.slice(2));
  } else if (
    (specifier.startsWith("./") || specifier.startsWith("../")) &&
    context.parentURL?.startsWith("file:") &&
    inside(fileURLToPath(context.parentURL))
  ) {
    base = resolvePath(dirname(fileURLToPath(context.parentURL)), specifier);
  } else {
    return nextResolve(specifier, context);
  }
  for (const candidate of [base, `${base}.ts`, join(base, "index.ts")]) {
    if (inside(candidate) && isFile(candidate)) {
      return { url: pathToFileURL(candidate).href, shortCircuit: true };
    }
  }
  throw new Error(`cannot resolve ${specifier} from ${context.parentURL} inside ${srcRoot}`);
}

function load(url, context, nextLoad) {
  if (!url.startsWith("file:") || !url.endsWith(".ts")) return nextLoad(url, context);
  const file = fileURLToPath(url);
  if (!inside(file)) throw new Error(`refusing to load ${file}: outside ${srcRoot}`);
  const source = elideTypeOnlyImports(stripTypeScriptTypes(readFileSync(file, "utf8"), { mode: "strip" }));
  return { format: "module", source, shortCircuit: true };
}

// stripTypeScriptTypes blanks types out in place, so a name that was only used as a type no longer
// appears outside its import. Remove those names, and the whole statement when none are left.
const namedImport = /import\s*\{([^}]*)\}\s*from\s*(["'][^"']+["'])\s*;?/g;

function elideTypeOnlyImports(code) {
  return code.replace(namedImport, (statement, specifiers, from, offset) => {
    const rest = code.slice(0, offset) + code.slice(offset + statement.length);
    const kept = specifiers
      .split(",")
      .map(s => s.trim())
      .filter(Boolean)
      .filter(s => {
        const local = s.split(/\s+as\s+/).pop();
        return new RegExp(`(?<![\\w$])${local.replace(/\$/g, "\\$")}(?![\\w$])`).test(rest);
      });
    return kept.length ? `import { ${kept.join(", ")} } from ${from};` : "";
  });
}
