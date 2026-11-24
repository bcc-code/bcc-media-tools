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

# 2. Build a cut (frames at 50 fps) and write it to the new item
python3 mkseq.py /tmp/seq.xml VX-516952:500:1000 VX-516952:3000:3500
./vs.sh PUT item/VX-NEW/sequence/vidispine /tmp/seq.xml

# 3. Check it and the links Vidispine created
./vs.sh GET item/VX-NEW/sequence/vidispine
./vs.sh GET item/VX-516952/relation
```

## Clean up

```bash
./vs.sh DELETE item/VX-NEW
# The relation on the source stays behind: find its id, then
./vs.sh DELETE relation/VX-REL
```
