# Guía rápida: Festplatten-Toolkit (fpt)

🇬🇧 [English guide](GUIDE.md) · 🇦🇹 [Anleitung auf Deutsch](ANLEITUNG.md)

> Esta traducción todavía no ha sido revisada por un hablante nativo de español.
> Las correcciones son bienvenidas: **Información y ayuda → Informar de un problema** en el programa,
> o una incidencia en GitHub.

fpt es un único programa, sin instalación, para Windows, Linux y macOS: borrar unidades de forma segura
(con certificado), recuperar datos, clonar, hacer copias de seguridad y diagnosticar.

## 1. Descargar e iniciar

- **Lo más sencillo:** en la [página de versiones](https://github.com/FleXIT01/Festplatten/releases/latest)
  descargue el archivo para su sistema.
- **Windows:** descargue [`fpt-gui-windows-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) y haga doble clic.
  Con winget: `winget install FleXIT01.Festplatten-Toolkit`.
  Windows muestra «Editor desconocido» porque fpt todavía no tiene una firma de pago. El código fuente es abierto y GitHub crea el programa a partir de él. Descargue fpt solo de la página oficial y [compruebe la descarga](GUIDE.md#check-your-download) (en inglés).
- **macOS:** descargue [`fpt-macos-app.zip`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip), descomprima y abra la app (la primera vez macOS pide permiso en *Ajustes del Sistema → Privacidad y seguridad*).
  Con Homebrew: `brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten` y luego `brew install fpt`.
- **Linux:** descargue [`fpt-linux-amd64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) e inicie `chmod +x fpt-linux-amd64 && ./fpt-linux-amd64 gui`, o instale el paquete (`apt`, `dnf`, `zypper` – véase el
  [README](../README.en.md#install-with-a-package-manager-from-290)).

La interfaz se abre en una ventana. fpt pide derechos de administrador porque accede directamente a las
unidades.

## 2. Elegir el idioma

- **Interfaz:** lista de idiomas abajo a la izquierda de la ventana. La elección se recuerda.
- **Menú de texto** (`fpt menu`): tecla **s** → «Sprache · Language · … · Idioma …».
- **Línea de comandos:** `fpt --lang es …` o la variable `FPT_LANG=es`.
- **Sistema Live:** en el menú de arranque «Weitere Sprachen / Other languages» →
  «Español, teclado español».

La primera vez se detecta automáticamente el idioma del sistema.

## 3. Borrar una unidad de forma segura

1. **Borrado seguro → Borrar una unidad de forma segura.**
2. Elija la unidad. La unidad del sistema está bloqueada por seguridad.
3. Deje el método **auto**: fpt elige el procedimiento adecuado según el tipo de unidad (disco duro, SSD,
   NVMe, memoria USB).
4. Compruebe el plan que se muestra y escriba la palabra de confirmación que se pide.
5. Al final se crea un **certificado firmado** (PDF, HTML, texto) en el idioma elegido.
   Se comprueba con `fpt cert verify <archivo>.json`.

## 4. Recuperar archivos borrados

- **Recuperación de datos → Buscar archivos borrados**: con nombres y carpetas (NTFS, FAT, exFAT, ext4,
  XFS, btrfs, ZFS, F2FS, HFS+, APFS …).
- **Recuperación de datos → Buscar archivos por firma**: tras un formateo, o si ya no se ve nada (fotos,
  vídeos, documentos …).
- Guarde siempre los archivos recuperados **en otra unidad**, nunca en la que se está analizando.
- Un disco que hace ruidos o va muy lento: no lo siga usando normalmente. Haga primero una copia con
  `fpt rescue` y trabaje sobre la copia.

## 5. Otras tareas habituales

| Tarea | En la interfaz |
|---|---|
| Pasar a un SSD más grande | **Clonación e imágenes → Clonar unidad** |
| ¿Está la unidad en buen estado? | **Diagnóstico → Salud / SMART** |
| ¿Qué sistema hay en la unidad? | **Diagnóstico → ¿Qué sistema operativo está instalado?** |
| Copias de seguridad periódicas | **Copia de seguridad** |
| Abrir una unidad cifrada (BitLocker, LUKS, VeraCrypt, FileVault) | **Cifrado → Abrir unidad cifrada** |
| Memoria USB de arranque con fpt | **USB y arranque → Crear memoria fpt Live** |

## 6. Ayuda

- **Información y ayuda → Informar de un problema** guarda un paquete de diagnóstico (sin contraseñas ni
  contenido de archivos) para adjuntarlo a una incidencia.
- Documentación completa: [guía en inglés](GUIDE.md), [manual en alemán](HANDBUCH.md).
