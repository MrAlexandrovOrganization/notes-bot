Synthetic interoperability fixtures. These files contain no user data.

* `basic.apkg` and `basic-legacy.apkg` are exports from the same temporary
  collection via Python Anki 25.09.2, `Collection.export_anki_package`,
  with `legacy=False` and `legacy=True`, no media or scheduling.
  Four Basic notes with explicit GUIDs notesQC000…notesQC003 cover two
  subdecks, Cyrillic tags and text, HTML, TeX and a Unicode circuit.
* `update.apkg` is a genanki 0.13.1 export of only notesQC000 using
  the same question and a changed explanation plus the optional Source.
  Use it after either basic fixture to verify updates by GUID.
