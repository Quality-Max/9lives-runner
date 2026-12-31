"""Independent validation in each schema's own draft; never print document/error payloads."""
import json
import sys
from pathlib import Path

from jsonschema import Draft202012Validator, FormatChecker
from jsonschema.validators import validator_for

repository = Path(__file__).resolve().parent.parent
root = repository / "docs" / "contracts"
# Schemas owned by others, kept as pinned copies.
external = {
    "mcp-registry": repository / "testdata" / "mcp-registry" / "server.schema.json",
    "sarif": repository / "testdata" / "sarif" / "sarif-schema-2.1.0.json",
}
# Resolve logical names only. Input never contributes a filesystem path.
schemas = {
    path.name.removesuffix(".schema.json"): path
    for path in root.glob("*.schema.json")
    if not path.is_symlink() and path.is_file()
}
schemas.update(external)
validators = {}
try:
    # The producer bounds its buffer; bound the validator's input too.
    raw = sys.stdin.buffer.read((4 << 20) + 1)
    if len(raw) > 4 << 20:
        raise ValueError("input limit")
    samples = json.loads(raw)
    for sample in samples:
        name = sample["schema"]
        if name not in validators:
            schema = json.loads(schemas[name].read_text(encoding="utf-8"))
            draft = validator_for(schema, default=None) if name in external else Draft202012Validator
            draft.check_schema(schema)
            validators[name] = draft(schema, format_checker=FormatChecker())
        if validators[name].is_valid(sample["document"]) != sample["valid"]:
            raise ValueError("schema mismatch")
except Exception:
    print("CLI schema validation failed", file=sys.stderr)
    sys.exit(1)
