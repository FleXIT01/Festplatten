# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.11.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.1/fpt-macos-arm64"
      sha256 "f89c75585876c7012fcb8d255de07546216ecb5f7cf31108d52e4b2623c76f13"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.1/fpt-macos-amd64"
      sha256 "643232cd71455a8c21931173f3e6c6367b0b3644b4f9cee3087302d986772cae"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.1/fpt-linux-arm64"
      sha256 "285e61397e8bb2ab9eeaff4f7b4517a1eff913d6b89a6132969018fe987efcb3"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.1/fpt-linux-amd64"
      sha256 "685bd6994846642ca2cc4b55e73b3568be0dce3cf1acbc917f17f804335d2d09"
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
