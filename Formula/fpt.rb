# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.11.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.0/fpt-macos-arm64"
      sha256 "09faccd141caacb07e03c292eeb58f4db0b9bcaa8cf85486735ce54847bcc97f"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.0/fpt-macos-amd64"
      sha256 "5b0ea4e3dba7b73b6250d5508564ef0f8c34f9a3516bdd5ed388d3ceabfd1b91"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.0/fpt-linux-arm64"
      sha256 "6f9373910f6b51a2eca0c4a80c376d910d0b926948ddaa4cf3cf37da4b7d9815"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.0/fpt-linux-amd64"
      sha256 "c210a0beef924095576f43b2a5f67878ea0a1498982a01a35f5c3d14021c1c92"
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
