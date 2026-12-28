# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.15.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.15.0/fpt-macos-arm64"
      sha256 "da5577b969bd58d50e36f29d49ca189c79a474b1fcf76030d591b0d2b3029729"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.15.0/fpt-macos-amd64"
      sha256 "565b8794b32cdcc9c19f708e04cc79fa52bfe447cc78778212feba504030564d"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.15.0/fpt-linux-arm64"
      sha256 "cc345001bd940a9cc3bb01955c8822bedf4a7144b6ff39896708502057b7e481"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.15.0/fpt-linux-amd64"
      sha256 "ed73d8909003f89fc64871a6a36b09802289f8d10f81640777cb7eab89d634be"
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
