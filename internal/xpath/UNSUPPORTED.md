# What the XPath engine does not do

XPath 3.1, F&O 3.1 and their options, as far as they are not implemented. Every
case of the W3C suite that fails because of one of them is listed with its
reason in `docs/accepted-failures/qt3.md`.

| What | What happens instead | What the W3C text says |
|---|---|---|
| XQuery (`fn:load-xquery-module`) | FOQM0006 (no XQuery processor) | F&O 3.1 §16.3.1: the error for where none is available |
| Static Typing Feature | types are checked when an expression is evaluated; only provably empty axis steps are reported, under `ParseStaticTyping` | XPath 3.1 §5.2: optional |
| `version` in a UCA collation URI | ignored; FOCH0002 under `fallback=no` for a version that cannot be | same |
| Names of months, days and eras in a language without data in the CLDR | English, marked `[Language: en]` | F&O 3.1 §9.8.4.8: allowed, languages are implementation-defined |
| Numbers as words in a language without rules in the CLDR, or beyond them | English; digits for `xsl:number` | F&O 3.1 §4.6.1: implementation-defined |
| The calendars AME, AS, CB, CL, CS, FE, KE, KY, ME, MS, NS, RS, SS, TE, VE and VS | the Gregorian one, marked `[Calendar: AD]` | F&O 3.1 §9.8.4.8: implementation-defined |
| Months by observation (Islamic), astronomical new years (Persian) | the arithmetical calendars | same |
| External entities in the text given to `fn:parse-xml` | not read, unless the host allows it (`Security.AllowParseXMLEntities`) | F&O 3.1 §14.7.1: how the tree is built is implementation-defined |

That `fn:parse-xml` reads no external DTD or entity by default is a matter of
security: the text it is given may come from anywhere, and a message from
outside could then name a file of the host. With the setting it reads those in
the directories that `engine.Security` opens, as a source document does.
