# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.18.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.18.0/fpt-macos-arm64"
      sha256 "909c072ba8c58f8884d6f1a112cf856476c81b5a26f9a7a1bf46170a3b4346cb"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.18.0/fpt-macos-amd64"
      sha256 "72c759535e5a1061f22eb7a2298c109cb5705a9115980c3272a11061161d92f5"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.18.0/fpt-linux-arm64"
      sha256 "5adf5aaeaeb8b58f0b050ae3ca0c631e82c89312957db1fccb86536b3d431952"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.18.0/fpt-linux-amd64"
      sha256 "bac14369560d26daabe6a2ea2b6ecc3fdf13da4d5137467f85af0b833f3eefbb"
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
