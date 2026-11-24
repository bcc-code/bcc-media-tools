#!/bin/sh
# Call the Vidispine API with the credentials from backend/.env, without
# printing them.
#
# usage: vs.sh METHOD PATH [body-file] [content-type]
#   vs.sh GET item/VX-519568/sequence/vidispine
#   vs.sh POST 'import/placeholder?container=1' placeholder-metadata.xml
#   vs.sh PUT item/VX-123/sequence/vidispine seq.xml
#
# Prints the response body followed by [HTTP <status>].
set -eu
ENV_FILE="$(cd "$(dirname "$0")/../.." && pwd)/.env"
g() { grep -E "^$1=" "$ENV_FILE" | head -1 | cut -d= -f2- | sed -e 's/^"//' -e 's/"$//'; }
U=$(g VIDISPINE_USERNAME)
P=$(g VIDISPINE_PASSWORD)
B=$(g VIDISPINE_BASE_URL)

if [ -n "${3:-}" ]; then
	curl -s -w '\n[HTTP %{http_code}]\n' --max-time 30 -u "$U:$P" -X "$1" \
		-H 'Accept: application/xml' -H "Content-Type: ${4:-application/xml}" \
		--data-binary "@$3" "$B/$2"
else
	curl -s -w '\n[HTTP %{http_code}]\n' --max-time 30 -u "$U:$P" -X "$1" \
		-H 'Accept: application/xml' "$B/$2"
fi
