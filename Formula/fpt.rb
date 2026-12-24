# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.13.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.0/fpt-macos-arm64"
      sha256 "1719dec27a7c665467de6443a490c1194f3b9732c601d0f38fb64c3911b9d929"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.0/fpt-macos-amd64"
      sha256 "6e6fc2d8b2a8b57ab39280bddb08142035053d96deb711006748c9b5955dd8af"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.0/fpt-linux-arm64"
      sha256 "c8ec1d4e81b7195ddc4559f5238f51665946c32f680ff445cfb0aa29b67307c2"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.13.0/fpt-linux-amd64"
      sha256 "c1d39f3b414d323ecd02cf993e4181c521abe19c1059b1b2c55a6604de530dbd"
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
