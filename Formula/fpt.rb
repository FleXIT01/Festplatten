# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.9.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.9.0/fpt-macos-arm64"
      sha256 "2c33ea2704079180237d83a963fe6e7fb2dc3b3734c8ec5e478b655b945630c1"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.9.0/fpt-macos-amd64"
      sha256 "68ec79fc0347eb182d5904c5387e7c8611e226ebdff1aa47d79ac61a41dbd527"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.9.0/fpt-linux-arm64"
      sha256 "e2e1032be80cd6d02ac8b5821f831b451c13476fb88079f988871431046ae2cd"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.9.0/fpt-linux-amd64"
      sha256 "5113c36676b4d9002597cc329a9aa111e862b4f84acbc9f3d6236146158f35ea"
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
