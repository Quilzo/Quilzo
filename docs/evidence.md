# Evidence in

How files become evidence in the security register: sealed by their hash,
read as hostile, graded by how they came in, and checkable after the file
itself has gone.

## What happens to a file

1. **It is sealed first.** The file is kept in the register's side store
   (`side/` under the store's directory), under its SHA-256, before
   anything parses it. On an encrypted store it is sealed with the
   store's own keyring. What is read is the file that was sealed. A file
   sealed for the first time is recorded in the audit log (`evidence.seal`)
   as whoever brought it, whether or not it can be read and whether or not
   a preview of it is ever confirmed; nothing is sealed while the audit log
   cannot take that entry.
2. **It is read as hostile.** Each format's reader holds the file to a size
   (64 MB), a nesting depth (64) and a number of records (200,000). A JSON
   document that gives a key twice in one object is refused, because two
   readers would read two different documents; where a format is decoded
   into structures (SARIF, a DSSE envelope), two keys that differ only in
   case count as the same key, because that is how the decoder reads them.
   Two keys of a JSON table's row that become one column heading are
   refused too. A workbook is read with the standard library's zip and XML
   readers alone: a zip bomb, an XML bomb, a document type declaration and
   a part nested past any real workbook are refused, and so are a workbook
   of more than four million cells, merged ranges and answer lists that
   would stand for more than two million, and defined names over more than
   256 wide ranges; no formula is worked out; no link is followed. Of a
   table, only the columns its map reads are kept in memory.
3. **Every fact says where it came from.** Each Observation and Evidence
   record carries its grade, the digest of the file, the place it was read
   from (a cell such as `Devices!B4`, a row, or a JSON pointer such as
   `/1/status_code`) and, when that place is one a person opening the file
   would not see, a taint: a hidden sheet, row or column (a row given no
   height and a column given no width count as hidden), a cell that shows
   nothing (a number format such as `;;;`, or text the colour of its
   background), a comment, a
   formula's cached result or a CSV cell a spreadsheet would run as one, a
   cell a defined name points at, a link to another workbook.
4. **What was read is kept beside the seal.** A list of every record the
   file yielded, each with the hash of its fields, is kept for good, and its
   digest is in the file's `RawFile` record. The bytes are kept for 400
   days after the file was last received, or for as long as a record read
   from it keeps what it names if that is longer (a statement about a
   control keeps its file for three years). The register's upkeep erases
   them when that is up, as it does everything it keeps beside the record
   (`quilzo register expire` runs it now), and every fact the file yielded
   still checks against what was known of the file and the list.
5. **It is written once.** The records go through `register.Put`, as the
   person or service who brought the file, in one commit, recorded in the
   audit log. A second import of the same file writes nothing.

What a file says about how the organisation's controls relate to a
framework (Prowler's compliance table, a Compliance Finding's standards) is
somebody else's mapping. It is never written: it waits on the register's
proposals ref, under the name `evidence-clerk`, for a person to decide.

## Grades

The grade is how the file came in, and nothing in the file changes it. A
signed file is verified against the keys pinned in the register, and never
against a key that came with the file or with the request.

| Grade | When |
|---|---|
| signed | A DSSE envelope whose signature checks against a key pinned with the approval of somebody other than whoever asked for it |
| imported | A table read through a column map that names the tool whose export it is, or any file a service brought |
| uploaded | Any other file a person brought: a scanner's output, a bill of materials, a table of their own |

The connector and CI grades are given by the modules that pull and push
facts (see [Sources](sources.md)), never by an import: a connector's run is
sealed and read the way a file is, through `Ingester.Collect`, and a
pipeline's push through `Ingester.Push`, and neither can be named on the
command line or in an import. No importer here gives the screenshot grade:
a picture is a person's statement, and is recorded as one.

A source belongs to the kind of actor that made it, a person or a service,
and takes facts from that kind alone. A table a person uploads under a
connector's or a service's source is refused, so it cannot overwrite what
the connector observed, whose records it would otherwise share.

## Formats

| Format | Reads |
|---|---|
| `csv`, `xlsx`, `json` | A table, through a column map a person confirmed: into observations, or any kind a table can make |
| `ocsf` | OCSF 1.1 to 1.5 findings (classes 2001, 2003 and 2004), a JSON list or JSON Lines |
| `cyclonedx` | CycloneDX 1.2 to 1.6 in JSON, with the VEX statements a bill carries |
| `spdx` | SPDX 2.2 and 2.3 in JSON |
| `sarif` | SARIF 2.1.0: open findings by rule, by severity and by kind, and what was suppressed in the source |
| `csaf` | CSAF 2.0 security advisories and VEX documents |
| `openvex` | OpenVEX |
| `dsse` | A DSSE envelope verified against a pinned key, holding an in-toto statement, or a bill of materials or a VEX document |
| `osquery` | osquery result logs, differential and snapshot, and Fleet query reports |
| `document` | A document a person reads, a PDF with text in it or plain text: sealed for a pipeline's readers to quote, and no fact by itself |

A table is read only through a column map in the register. `quilzo evidence
draft-map` and the Import screen draft one from the table's headings, with
the first rows it would read; a person changes what is wrong and confirms
it, once. The grade, the raw digest and the place are the importer's to
write, and a map that reads them from a column is refused. So is who
stated a piece of evidence: a statement read from a table is the person's
who brings the file, named by the pseudonym the surface knows for them,
and is refused where the surface knows none (no surface passes a
pseudonym yet, so statements come in only as test runs' evidence for now).
A table is never read into a Decision, an Acknowledgement or a
MetricValue: each is never changed once written and is made by what it
records, so a table read into one would name a decider or a reader who
never acted, or a figure nothing computed, for good.

## Documents and readings

An auditor's report, a certificate or a penetration test's findings says
what it says in sentences, not in fields. It comes in as a `document`:
sealed as any file is, refused when it has no text a reader could quote (a
picture, a binary, a PDF of scanned pages), and yielding no fact. What it
says is read out of it by a pipeline, and held to its words by code.

1. **A person points a pipeline at it.** `quilzo agent run NAME --model
   --file DIGEST` runs a pipeline that holds `evidence_text`, for somebody
   who may read evidence. The file's text is read through the gate, and the
   run is labelled restricted before any model sees it, so only a route
   that accepts restricted data is sent it. The text is the file's bytes
   when they are text, or the text in a PDF, with what draws nothing taken
   out; a step is shown the first 32 KiB of it.
2. **Its readers quote it.** A reader step that declares fields (`date`,
   `count`, `money`, `yes-no`, `text`) claims each value with the words it
   rests on. Code finds the words in the file's text and reads the value
   back out of them, or the claim is refused, as a pipeline refuses any
   claim. A checker is shown only those words.
3. **What they read is kept as a reading.** Each value a reader read for a
   declared field, out of a file, that stood or that a checker refuted, is
   found again by code in the sealed bytes read anew, and written by the
   evidence clerk as an `Extracted` record: the file, the field, the value,
   the words (held beside the record, as every record's words are), where
   in the file's text they are, the model route that read it, and two
   verdicts. `span` says whether code found the words at their place and
   the value in them; `checker` is `verified` only when a checker on
   another model than the reader held to it, since a check by the model
   that read is a second look, not a second opinion. A field one run read
   two ways is kept neither way, and said. The file is kept for as long as
   its readings are.
4. **A reading is never evidence by itself.** No figure, status or
   coverage reads one. A control test's query may read `Extracted` only
   when it holds to `span` and `checker` both `verified`, or to `confirmed`
   being there; any other query of it is refused before it runs, so a test
   counts a model's reading only once it is promoted, and its run's
   evidence is what moves the control.
5. **A person may confirm one.** `quilzo evidence confirm READING`, or the
   file's page in the admin, asks for it; somebody who may read evidence
   approves it under the `confirmed-reading` rule, on Sign-off, where the
   words it quotes are shown beside the button, or at the console. A
   confirmed reading is not read over: a later run that reads the field
   another way is said, and changes nothing. Nobody writes a reading by
   hand; a person's part is to confirm one.

What is not done: text is read out of a PDF by the program's own reader,
which reads text drawn as text and not pictures of it, so a scanned report
has none; a place in a reading is a place in the file's text, not in its
bytes, and no page is given; and a reader is shown the first 32 KiB of a
file, so a value further in is not read.

## On every surface

- `quilzo ingest FORMAT FILE [--source NAME] [--map NAME] [--preview]`
- `quilzo evidence list | show FILE | verify [FILE] | readings [FILE] |
  confirm READING | maps | keys | draft-map | confirm-map | pin`
- The admin's **Evidence** screens: the files, one file with whether it
  checks and what pipelines read from it, the import with a preview of
  every record before anything is written, column maps and pinned keys. Confirming an import writes what
  the preview showed or nothing: if the file reads otherwise by then (a
  column map changed in between), it says to look again.
- The agent interface: `evidence_files`, `evidence_verify`,
  `evidence_text` (a sealed file's text, which is what a pipeline reads),
  `evidence_readings` and `evidence_ingest`; the last writes, and a model
  is refused it as every write to the register refuses one.
- The content API reads: `/api/v1/evidence/formats`, `/files`,
  `/files/{id}` and `/verify`; and `POST /api/v1/evidence/import?format=`
  brings a file in under the checks `quilzo ingest` holds it to (the
  caller's policy, the grade by how it came, the audit log), with `source`
  and `map` as `ingest` takes them. A pipeline pushes through the same
  route (see [Sources](sources.md)).
- Column maps are confirmed by a person, on the command line or the
  Evidence screens. A key is asked to be pinned the same way, and pinning it
  is a decision: it waits, and is approved through the approvals module by
  somebody other than whoever asked for it, on Sign-off with a passkey or at
  the console with `quilzo approval approve ID --surface HASH`, unless they
  are the only person who may, who then approves it alone, marked so. Nobody
  pins their own key and has their own envelopes graded as signed by a third
  party. A key pinned before a pin was a decision verifies nothing until it
  is pinned again. The agent interface and the content API read them as the
  register records they are (`register_list` with the kind `ColumnMap` or
  `PinnedKey`, and `/api/v1/register/...`), and have no operation that
  confirms a map or pins a key.

## What is and is not verified here

- Each reader is tested against fixtures in `internal/evidence/testdata`,
  written from each format's published specification and the documented
  output of the tools named. They have not been checked against exports
  from live accounts. Report a file that reads wrongly.
- The content API's import writes what it reads at once: it has no
  preview. Look at a file on the command line or the Import screen first.
- CycloneDX in XML, SPDX 3 (JSON-LD) and Sigstore's keyless signatures are
  not read, and are refused rather than misread.
- Importers for particular GRC tools' exports are not built: their formats
  cannot be checked here. A GRC tool's CSV, workbook or JSON export comes in
  through a column map that names the tool. Nothing checks that a table
  came from the tool its map names: "imported" rather than "uploaded" is the
  word of the person who confirmed the map.
- A preview on the command line (`--preview`) or through the agent
  interface (`preview: true`) is not bound to the import that follows it, as
  the Import screen's is: read the preview, then import, knowing that a map
  changed in between reads the file through the change.
- The SARIF reader came, with its tests, from a security team's own tools;
  a digest of its shared fixture is held in its tests. A severity is the
  tool's `security-severity` on the published bands (9.0 critical, 7.0 high,
  4.0 medium) and, only where a result has none, its level, which the notes
  say. That source's conversion of results into its own alerts, and its
  SARIF writer, were not carried over, with their tests: Quilzo reads SARIF
  and writes none.
