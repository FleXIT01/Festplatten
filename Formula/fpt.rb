# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.12.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.12.0/fpt-macos-arm64"
      sha256 "008969953d39c138670d23d89178c906719d04ed221be420133c2733bb83dd7d"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.12.0/fpt-macos-amd64"
      sha256 "3d1beb5259d41c897f09a50e7cb1067cba72c3b99d2f5033decbe2e5f3a628e6"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.12.0/fpt-linux-arm64"
      sha256 "ada14b9fa99a2f25a8570a7f4487d246d703d071a60662560d8821420037b41b"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.12.0/fpt-linux-amd64"
      sha256 "43482676fd2b60a8557e810dce9aad1295bd9bce4cbbefb228f5cc987705b931"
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
