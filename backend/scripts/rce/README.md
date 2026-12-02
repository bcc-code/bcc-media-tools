# RCE sandbox scripts

Helpers for checking rough cuts on the sandbox Vidispine. Findings
are in [docs/rough-cut-editor-plan.md](../../../docs/rough-cut-editor-plan.md) §9.
Credentials are read from `backend/.env` and never printed.

**Sandbox only.** The test and `vs.sh` can write to Vidispine; don't point `backend/.env` at
production while using them.

## Test save

Saving a cut is the Go integration test: it builds the cut with the editor's
own code (`buildSequence`, `sequenceMetadata`), creates the item, writes the
sequence, reads it back and checks the links Vidispine made, then deletes
what it created.

```bash
cd backend
VIDISPINE_TEST_URL=http://c6.lan.bcc.media:8080/API \
  go test -tags integration ./cmd/server/ -run TestRoughCutAgainstVidispine -v
```

`RCE_TEST_MEETING` and `RCE_TEST_INTRO` pick other sources,
`RCE_TEST_EMAIL` creates the cut as that Cantemo user (RunAs), and
`VIDISPINE_TEST_KEEP=1` keeps the items to look at in Cantemo (clean up
below). The test file lists the details.

Look at a cut and the links on a source with `vs.sh`:

```bash
cd backend/scripts/rce
./vs.sh GET item/VX-NEW/sequence/vidispine
./vs.sh GET item/VX-516952/relation
```

## Check how Export reads a cut

Runs the export pipeline's data step (bcc-media-flows `GetDataForExport`)
against Vidispine, read-only, without starting a workflow:

```bash
cd backend
go run ./scripts/rce/exportcheck -lang nor VX-NEW
```

## Clean up

```bash
./vs.sh DELETE item/VX-NEW
# The relation on the source stays behind: find its id, then
./vs.sh DELETE relation/VX-REL
```
