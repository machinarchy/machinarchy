# Turns docs/api/swagger.json (Swagger 2.0, as swag writes it) into OpenAPI 3.
# oasdiff reads only OpenAPI 3: given a 2.0 file it reports nothing for a
# removed response field and does not say so. Covers what swag generates for
# this API; anything it does not know is an error, never dropped in silence.
def refs: walk(if type == "object" and (.["$ref"]? | type) == "string"
  then .["$ref"] |= sub("^#/definitions/"; "#/components/schemas/") else . end);
def known($what; $allowed):
  (keys - $allowed) as $new
  | if $new == [] then . else error("openapi3.jq does not know \($new) in a \($what)") end;
def parameter:
  known("parameter"; ["name", "in", "description", "required", "type", "format", "enum", "items",
    "default", "minimum", "maximum", "minLength", "maxLength", "pattern", "collectionFormat"])
  | . as $p
  | {name, in, description, required: (.required // false)}
  + {schema: ($p | del(.name, .in, .description, .required, .collectionFormat))};
def response($types):
  known("response"; ["description", "schema", "headers"]) |
  {description: (.description // "")}
  + (if .headers then {headers: (.headers | map_values({description, schema: {type}}))} else {} end)
  + (if .schema then {content: (.schema as $s | $types | map({(.): {schema: $s}}) | add)} else {} end);
def operation:
  known("operation"; ["tags", "summary", "description", "operationId", "deprecated", "consumes",
    "produces", "security", "parameters", "responses"]) |
  (.consumes // ["application/json"]) as $in | (.produces // ["application/json"]) as $out
  | (.parameters // []) as $p | ($p | map(select(.in == "body")) | first) as $body
  | del(.consumes, .produces)
  | .parameters = ($p | map(select(.in != "body") | parameter))
  | (if $body then .requestBody = {required: ($body.required // false),
      content: ($in | map({(.): {schema: $body.schema}}) | add)} else . end)
  | .responses |= map_values(response($out));
if .swagger != "2.0" then error("not a Swagger 2.0 document") else . end
| known("document"; ["swagger", "info", "basePath", "paths", "definitions", "securityDefinitions"])
| {openapi: "3.0.3", info, paths: (.paths | map_values(map_values(operation))),
   components: {schemas: .definitions, securitySchemes: .securityDefinitions}} | refs
