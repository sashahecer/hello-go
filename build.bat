@echo off
rem Builds the agent from ALL .go files of the package into main.exe.
rem Usage: build.bat   (then run main.exe)
go build -o main.exe .
if errorlevel 1 (
  echo BUILD FAILED
  exit /b 1
)
echo BUILD OK: main.exe
