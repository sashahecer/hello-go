#!/bin/bash
# Builds the agent from ALL .go files of the package into main.exe.
# Usage: bash build.sh   (then run ./main.exe)
set -e
go build -o main.exe .
echo "BUILD OK: main.exe"
