# RCE sandbox scripts

Helpers used to test saving a rough cut on the sandbox Vidispine. Findings
are in [docs/rough-cut-editor-plan.md](../../../docs/rough-cut-editor-plan.md) §9.
Credentials are read from `backend/.env` and never printed.

**Sandbox only.** These write to Vidispine; don't point `backend/.env` at
production while using them.

## Test save

```bash
cd backend/scripts/rce

# 1. Create a sequence item (prints its VXID)
./vs.sh POST 'import/placeholder?container=1' placeholder-metadata.xml

# 2. Build a cut and write it to the new item.
#    Clip = VXID:IN:OUT[:FPS[:CHANNELS]], frames at FPS (default 50, 8 channels)
python3 mkseq.py /tmp/seq.xml VX-516952:0:500:50:8 VX-519332:7500:9000:25:16
./vs.sh PUT item/VX-NEW/sequence/vidispine /tmp/seq.xml

# 3. Check it and the links Vidispine created
./vs.sh GET item/VX-NEW/sequence/vidispine
./vs.sh GET item/VX-516952/relation
```

To create the cut as a person instead of the service account, set `RUN_AS`
to their Vidispine username (the Cantemo username):

```bash
RUN_AS=some.user ./vs.sh POST 'import/placeholder?container=1' placeholder-metadata.xml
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
