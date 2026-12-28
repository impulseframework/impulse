## Checks

    go generate ./...           # regenerate; cmd/generate's test fails on drift, and each
                                # program prints its schema warnings as Warning: lines
    go test ./...               # needs podman for the emulator
    golangci-lint-v2 run
    for w in apps/*/web; do (cd "$w" && bun run build && bun run lint && bun run test); done

A run that removes a generated Go file it no longer writes (after a resource, a method, an
auth or an outlet is removed or renamed) says so in its last lines, and `go generate ./...`
then exits 1 with `no such file or directory`: the go command lists every package's files
before it runs the generator and stops at one that is gone when it reaches it. The generation
is complete; run the command once more and it finishes. `impulse` runs it the second time
itself wherever it regenerates.

A generate program is three files in its directory: `generator.go` declares the generator
(`newGenerator`), `main.go` runs it and prints every schema warning the run raised (an index a
listed tenant-scoped resource wants, a tenant resolved through a join path, an enumeration
table too large to bake), and `warnings_test.go` pins the accepted set as typed values, none
to start: a new warning fails `go test` until the schema is fixed or the warning's value is
added to the test, which records the acceptance in code. The two tests that regenerate
(`cmd/generate`'s and each program's) take the module's generation lock first (the
framework's `generationtest.Exclusive`): `go test` runs packages in parallel processes,
and one module is regenerated once at a time. Run with `-audit`, the program also
prints the audit pass's findings (`Audit:` lines, advisory and never printed by a plain
generation); `impulse audit` runs every program that way, and `impulse check` lists the
warning lines under its regen result.
