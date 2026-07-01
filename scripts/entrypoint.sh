#!/bin/sh
set -eu

include_todo_flag=""
if [ "${APPLY_INCLUDE_TODO:-false}" = "true" ]; then
  include_todo_flag="--include-todo"
fi

./monitorctl sync --output outputs/monitors.json $include_todo_flag
exec ./monitorctl apply $include_todo_flag
