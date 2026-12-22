# agentwatch

Before the first action, open the development wiki through MCP and follow its reading procedure:
wikilayer://wikilayer.org/smee-again/codestyle
Read all common rules, scan the entire task outline, and read every section that could affect the work. Before the first edit, record what you read and why you skipped any top-level task branch.

Transcripts hold private project content. Test fixtures in `testdata/` are
written by hand, short and made up; never copy a real transcript into the
repository. Breach patterns live in `patterns.yaml`, each naming the wiki block
it comes from; a new pattern gets a breach and a near miss in
`testdata/breaches.jsonl`.
