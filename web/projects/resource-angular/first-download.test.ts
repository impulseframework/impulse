import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { dirname, join, relative } from 'node:path';
import { describe, expect, it } from 'bun:test';
import ts from 'typescript';

// What an application's first download holds of this package. The route generator loads
// the resource pages on demand (an `import()` of the resource entry point), but the
// bundler puts the whole resource module in the first download as soon as one file the
// application loads at start imports one name from it, and no build fails on that: the
// size warning stops nothing. A file an application loads at start may import any entry
// point of this package, so from the index of each this follows every import and export
// that brings a value, across files and entry points, and expects never to reach the
// resource entry point. An entry point an application does not load at start is left out
// by name (notLoadedAtStart). An `import()` is not followed, and neither is a statement
// marked `type`, since neither puts code in the first download.
const root = join(process.cwd(), 'projects', 'resource-angular');
const scope = '@impulseframework/resource-angular';
const resourceEntry = join(root, 'resource');

/** A file of the package by its path from the package's directory, as a chain names it. */
const named = (file: string): string => relative(root, file);

/** Whether a file is part of the resource entry point. */
const inResource = (file: string): boolean => file === resourceEntry || file.startsWith(`${resourceEntry}/`);

/**
 * The file an import names, inside this package: an entry point by its package path
 * (its index), or a file by a relative path, as `name.ts` or `name/index.ts`. Undefined
 * for an import of another package, which is not followed.
 */
function resolved(importer: string, source: string): string | undefined {
  let base: string;
  if (source === scope) {
    base = root;
  } else if (source.startsWith(`${scope}/`)) {
    base = join(root, source.slice(scope.length + 1));
  } else if (source.startsWith('.')) {
    base = join(dirname(importer), source);
  } else {
    return undefined;
  }
  for (const candidate of [`${base}.ts`, join(base, 'index.ts')]) {
    if (existsSync(candidate)) {
      return candidate;
    }
  }
  throw new Error(`${named(importer)} imports ${source}, which names no file of the package`);
}

/**
 * Whether a statement brings a value: an import or an export from another module that is
 * not marked `type`, and that names at least one binding not marked `type` (or none at
 * all, as `export *` and an import for its effects do).
 */
function bringsValue(statement: ts.ImportDeclaration | ts.ExportDeclaration): boolean {
  if (ts.isImportDeclaration(statement)) {
    const clause = statement.importClause;
    if (clause === undefined) {
      return true;
    }
    if (clause.isTypeOnly) {
      return false;
    }
    const bindings = clause.namedBindings;
    if (clause.name !== undefined || bindings === undefined || ts.isNamespaceImport(bindings)) {
      return true;
    }
    return bindings.elements.length === 0 || bindings.elements.some((element) => !element.isTypeOnly);
  }
  if (statement.isTypeOnly) {
    return false;
  }
  const clause = statement.exportClause;
  if (clause === undefined || ts.isNamespaceExport(clause)) {
    return true;
  }
  return clause.elements.length === 0 || clause.elements.some((element) => !element.isTypeOnly);
}

/** The files of the package a file brings values from, by its static imports and exports. */
function valueImports(file: string): string[] {
  const source = ts.createSourceFile(file, readFileSync(file, 'utf8'), ts.ScriptTarget.Latest, false);
  const found: string[] = [];
  for (const statement of source.statements) {
    if (!(ts.isImportDeclaration(statement) || ts.isExportDeclaration(statement))) {
      continue;
    }
    const specifier = statement.moduleSpecifier;
    if (specifier === undefined || !ts.isStringLiteral(specifier) || !bringsValue(statement)) {
      continue;
    }
    const target = resolved(file, specifier.text);
    if (target !== undefined) {
      found.push(target);
    }
  }
  return found;
}

interface Walk {
  /** Every file reached, the resource entry point's own left out. */
  reached: Set<string>;
  /**
   * One chain of files for each file outside the resource entry point that imports it,
   * from the start that reaches it first to the file of the resource entry it imports.
   */
  chains: string[];
}

/** Follows the value imports from the starting files, breadth first, stopping at the resource entry point. */
function walk(starts: readonly string[]): Walk {
  const reachedFrom = new Map<string, string | undefined>(starts.map((start) => [start, undefined]));
  const queue = [...starts];
  const chains: string[] = [];
  const chainTo = (file: string): string[] => {
    const before = reachedFrom.get(file);
    return before === undefined ? [named(file)] : [...chainTo(before), named(file)];
  };
  for (let next = queue.shift(); next !== undefined; next = queue.shift()) {
    const importer = next;
    const imported = [...new Set(valueImports(importer))];
    const intoResource = imported.find(inResource);
    if (intoResource !== undefined) {
      chains.push([...chainTo(importer), named(intoResource)].join(' → '));
    }
    for (const target of imported) {
      if (!inResource(target) && !reachedFrom.has(target)) {
        reachedFrom.set(target, importer);
        queue.push(target);
      }
    }
  }
  return { reached: new Set(reachedFrom.keys()), chains };
}

const entry = (name: string): string => join(root, name, 'index.ts');

/** The entry points of the package: each directory of it that has an index. */
const entryPoints = (): string[] =>
  readdirSync(root, { withFileTypes: true })
    .filter((directory) => directory.isDirectory() && existsSync(entry(directory.name)))
    .map((directory) => directory.name);

/**
 * The entry points an application does not load at start, which may import the resource
 * entry point at the top of a file: the change history, which only the resource pages open.
 */
const notLoadedAtStart = ['change-history'];

describe('what an application loads at start', () => {
  it('brings nothing of the resource entry point from any entry point an application loads at start', () => {
    const starts = entryPoints().filter((name) => name !== 'resource' && !notLoadedAtStart.includes(name));
    // What an application's configuration, routes, menu and login page import is among them.
    for (const name of ['application', 'auth-login-methods', 'identity-pages', 'resource-route-generator']) {
      expect(starts).toContain(name);
    }
    const { reached, chains } = walk(starts.map(entry));
    // The walk follows imports inside an entry point: a resolver that found nothing would
    // reach nothing but the indexes it started from, and pass.
    expect(reached).toContain(join(root, 'identity-pages', 'identity-pages.ts'));
    expect(chains).toEqual([]);
  });

  it('names the chain of files where a file imports the resource entry point at its top', () => {
    // The change history is reached only from the resource pages, and imports the
    // resource entry point in a file of its own: the walk must say so.
    const { chains } = walk([entry('change-history')]);
    expect(chains).toEqual([
      'change-history/index.ts → change-history/change-history-dialog.component.ts → resource/index.ts',
    ]);
  });
});
