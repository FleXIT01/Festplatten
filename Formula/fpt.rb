# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.14.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.1/fpt-macos-arm64"
      sha256 "12d142b1175f987aea3651a20dcf4f1a3a0f73d37696948ed519f4a2173ffc29"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.1/fpt-macos-amd64"
      sha256 "d0f0d65c802b9e0e4390454e54ab21e63633bbe416a47be196e2005be49b3313"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.1/fpt-linux-arm64"
      sha256 "82a7423d11a02155aedaa39b6bc3b6930aea4a1917e6703d06d37db4a23759bf"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.14.1/fpt-linux-amd64"
      sha256 "75d99a2424c3b4b8c03768fe56d165a5d3dea076fe746b291229386b2c4c68e1"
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
