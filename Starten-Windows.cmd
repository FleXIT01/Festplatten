@echo off
rem Startet das Festplatten-Toolkit (Programmfenster, fragt nach Administratorrechten).
rem Beim ersten Mal laedt es das Programm aus der neuesten Veroeffentlichung nach Programm\Windows\ und
rem prueft die Pruefsumme.
setlocal
set "ORDNER=%~dp0Programm\Windows"
set "ZIEL=%ORDNER%\Festplatten-Toolkit.exe"
set "URL=https://github.com/FleXIT01/Festplatten/releases/latest"
set "DATEI=fpt-gui-windows-amd64.exe"
if /i "%PROCESSOR_ARCHITECTURE%%PROCESSOR_ARCHITEW6432%"=="x86" set "DATEI=fpt-windows-386.exe"
if /i "%PROCESSOR_ARCHITECTURE%"=="ARM64" set "DATEI=fpt-gui-windows-arm64.exe"
ver | findstr /c:" 6." >nul && set "DATEI=fpt-gui-windows-legacy-amd64.exe"
if "%DATEI%"=="fpt-gui-windows-legacy-amd64.exe" if /i "%PROCESSOR_ARCHITECTURE%%PROCESSOR_ARCHITEW6432%"=="x86" set "DATEI=fpt-windows-legacy-386.exe"
if exist "%ZIEL%" goto start
echo Lade fpt herunter (rund 18 MB) ...
if not exist "%ORDNER%" mkdir "%ORDNER%"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; try { [Net.ServicePointManager]::SecurityProtocol=3072; $w=New-Object Net.WebClient; $t=$env:ZIEL+'.laden'; $w.DownloadFile($env:URL+'/download/'+$env:DATEI,$t); $z=$w.DownloadString($env:URL+'/download/SHA256SUMS.txt') -split '\r?\n' | Where-Object { ($_ -split '\s+')[1] -eq $env:DATEI }; $f=[IO.File]::OpenRead($t); $h=[BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($f)).Replace('-',''); $f.Close(); if (-not $z -or ($z -split '\s+')[0] -ne $h) { Remove-Item $t; throw 'Pruefsumme stimmt nicht - Datei verworfen.' }; Move-Item $t $env:ZIEL } catch { Write-Host $_.Exception.Message; exit 1 }"
if errorlevel 1 (
  echo Herunterladen fehlgeschlagen. Die Download-Seite wird geoeffnet - dort %DATEI% laden.
  if not defined FPT_NUR_LADEN start "" "%URL%" & pause
  exit /b 1
)
:start
if defined FPT_NUR_LADEN exit /b 0
start "" "%ZIEL%" %*
