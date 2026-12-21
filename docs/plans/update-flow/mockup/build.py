"""Puts trace.json into index.src.htm and writes index.htm, a page with no other files.

The page has no "{{" in it, because core's tests read every .html file under the repo as a template."""
import json
import pathlib

here = pathlib.Path(__file__).parent
trace = json.dumps(json.loads((here / "trace.json").read_text()), ensure_ascii=False).replace("</", "<\\/").replace("{{", "\\u007b\\u007b")
source = (here / "index.src.htm").read_text()
assert source.count("__TRACE__") == 1
(here / "index.htm").write_text(source.replace("__TRACE__", trace))
