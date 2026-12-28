# Guide rapide : Festplatten-Toolkit (fpt)

🇬🇧 [English guide](GUIDE.md) · 🇦🇹 [Anleitung auf Deutsch](ANLEITUNG.md)

> Cette traduction n'a pas encore été relue par une personne de langue maternelle française.
> Les corrections sont les bienvenues : **Infos et aide → Signaler un problème** dans le programme,
> ou un ticket sur GitHub.

fpt est un programme unique, sans installation, pour Windows, Linux et macOS : effacer des disques de façon
sécurisée (avec certificat), récupérer des données, cloner, sauvegarder et diagnostiquer.

## 1. Télécharger et démarrer

- **Le plus simple :** sur la [page des versions](https://github.com/FleXIT01/Festplatten/releases/latest),
  téléchargez le fichier pour votre système.
- **Windows :** téléchargez [`fpt-gui-windows-amd64.exe`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-gui-windows-amd64.exe) et double-cliquez dessus.
  Avec winget : `winget install FleXIT01.Festplatten-Toolkit`.
  Windows affiche « Éditeur inconnu » parce que fpt n'a pas encore de signature payante. Le code source est ouvert et GitHub construit le programme à partir de celui-ci. Téléchargez fpt uniquement depuis la page officielle et [vérifiez le téléchargement](GUIDE.md#check-your-download) (en anglais).
- **macOS :** téléchargez [`fpt-macos-app.zip`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-macos-app.zip), décompressez et ouvrez l'application (au premier lancement, macOS demande une confirmation dans *Réglages Système → Confidentialité et sécurité*).
  Avec Homebrew : `brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten` puis `brew install fpt`.
- **Linux :** téléchargez [`fpt-linux-amd64`](https://github.com/FleXIT01/Festplatten/releases/latest/download/fpt-linux-amd64) et lancez `chmod +x fpt-linux-amd64 && ./fpt-linux-amd64 gui`, ou installez le paquet (`apt`, `dnf`, `zypper` – voir
  [README](../README.en.md#install-with-a-package-manager-from-290)).

L'interface s'ouvre dans une fenêtre. fpt demande les droits d'administrateur, car il accède directement
aux disques.

## 2. Choisir la langue

- **Interface :** liste de langues en bas à gauche de la fenêtre. Le choix est conservé.
- **Menu texte** (`fpt menu`) : touche **s** → « Sprache · Language · Langue … ».
- **Ligne de commande :** `fpt --lang fr …` ou la variable `FPT_LANG=fr`.
- **Système Live :** dans le menu de démarrage, « Weitere Sprachen / Other languages » →
  « Français, clavier français ».

La langue du système est reconnue automatiquement au premier lancement.

## 3. Effacer un disque de façon sécurisée

1. **Effacement sécurisé → Effacer un disque de façon sécurisée.**
2. Choisissez le disque. Le disque système est bloqué par sécurité.
3. Gardez la méthode **auto** : fpt choisit la bonne procédure selon le type de disque (disque dur, SSD,
   NVMe, clé USB).
4. Vérifiez le plan affiché, puis tapez le mot de confirmation demandé.
5. À la fin, un **certificat signé** (PDF, HTML, texte) est créé dans la langue choisie.
   Il se vérifie avec `fpt cert verify <fichier>.json`.

## 4. Récupérer des fichiers supprimés

- **Récupération de données → Retrouver des fichiers supprimés** : avec noms et dossiers
  (NTFS, FAT, exFAT, ext4, XFS, btrfs, ZFS, F2FS, HFS+, APFS …).
- **Récupération de données → Rechercher des fichiers par signature** : après un formatage, ou si rien
  n'est plus visible (photos, vidéos, documents …).
- Enregistrez toujours les fichiers récupérés **sur un autre disque**, jamais sur celui qu'on analyse.
- Un disque qui claque ou devient très lent : n'y accédez plus normalement. Faites d'abord une copie avec
  `fpt rescue`, puis travaillez sur la copie.

## 5. Autres tâches courantes

| Tâche | Dans l'interface |
|---|---|
| Passer à un SSD plus grand | **Clonage et images → Cloner un disque** |
| Le disque est-il encore en bon état ? | **Diagnostic → Santé / SMART** |
| Quel système est sur le disque ? | **Diagnostic → Quel système d’exploitation est installé ?** |
| Sauvegardes régulières | **Sauvegarder** |
| Ouvrir un disque chiffré (BitLocker, LUKS, VeraCrypt, FileVault) | **Chiffrement → Ouvrir un lecteur chiffré** |
| Clé USB de démarrage avec fpt | **USB et démarrage → Créer une clé fpt Live** |

## 6. Aide

- **Infos et aide → Signaler un problème** enregistre un paquet de diagnostic (sans mots de passe ni contenu
  de fichiers) à joindre à un ticket.
- Documentation complète : [guide en anglais](GUIDE.md), [manuel en allemand](HANDBUCH.md).
