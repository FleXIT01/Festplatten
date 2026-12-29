# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.16.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.0/fpt-macos-arm64"
      sha256 "05bbdcabd276ad1e3d5423878b73c26c68ffacc747608230443bb762898886ea"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.0/fpt-macos-amd64"
      sha256 "a3c836d2eb7b892fcdb76aded164e412389cb3a045fbebce5a2167bb54e108fc"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.0/fpt-linux-arm64"
      sha256 "877db346f4d9004d0dc230ed6505d3ef8a5665c2c061f95b496036131053d203"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.0/fpt-linux-amd64"
      sha256 "3feb69b43e6bafe183dd68da63f57ad088b10f9d3b32dfaa3240a0d811caf6ba"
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
