# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.14.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.0/fpt-macos-arm64"
      sha256 "a01365f30115c3c9eb038d288122798792c032cfcfcce9c8aec30273bc270643"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.0/fpt-macos-amd64"
      sha256 "390669691dad1fd81205016d94bd4b6f9477b633fe9ac7b3da7b7ff7b36be088"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.0/fpt-linux-arm64"
      sha256 "7ae687ccb98c2b7d5b7924446730555d0a955ef689ddcc53d4e930faccaa65f6"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.0/fpt-linux-amd64"
      sha256 "b6aa073f1e15c3d7e590dfdf8042342eb2375e58a47b4d689510c23c4896c708"
    end
  end

  def install
    f = Dir["fpt-*"].first
    chmod 0755, f
    bin.install f => "fpt"
    generate_completions_from_executable(bin/"fpt", "completion")
    (man1/"fpt.1").write Utils.safe_popen_read(bin/"fpt", "man")
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/fpt --version")
    assert_match "backup", shell_output("#{bin}/fpt __complete back")
  end
end
