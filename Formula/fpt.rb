# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.17.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.17.0/fpt-macos-arm64"
      sha256 "222404113cf7f50ea598ccba57f1f7e4a1d4b77c80b489eb764a5d19b8543b08"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.17.0/fpt-macos-amd64"
      sha256 "6e80bc8b548abd32628a2b478abb4d9e9f8041fc701dec2065aec35fedd4a12f"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.17.0/fpt-linux-arm64"
      sha256 "0ecd9e0eaf891452804a9f38fc628cc05184e38acb9c209af879047a0fefcc93"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.17.0/fpt-linux-amd64"
      sha256 "86b1cf23c4d93346dc4e9ffe1df7f5b0868c02038fb4f301756bd4ab685c6d46"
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
