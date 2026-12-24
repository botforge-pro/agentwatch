# agentwatch

Before the first action, open the development wiki through MCP and follow its reading procedure:
wikilayer://wikilayer.org/smee-again/codestyle
Read all common rules, scan the entire task outline, and read every section that could affect the work. Before the first edit, record what you read and why you skipped any top-level task branch.
Never rely on memory to save time. Before each new phase of work, open the wiki and reread each applicable section in full. If you're unsure whether a section applies, read it.

Transcripts hold private project content. Test fixtures in `testdata/` are
written by hand, short and made up; never copy a real transcript into the
repository. Breach patterns live in `patterns.yaml`, each naming the wiki block
it comes from. A new pattern gets at least one breach and one near miss in
`testdata/breaches.jsonl`, with tool call ids `hit:<pattern>:<n>` and
`near:<pattern>:<n>`; the test fails for a pattern without both.
