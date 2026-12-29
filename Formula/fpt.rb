# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.16.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.1/fpt-macos-arm64"
      sha256 "1907cf9622c7f1dcbbaf677d2ce3ba2b69d1527e71f7a67c9129512073276d7a"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.1/fpt-macos-amd64"
      sha256 "a803eda30b03962309602417a65cdde7d9efd687658efe1b19083f67b0f23ead"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.1/fpt-linux-arm64"
      sha256 "95bba213dffd901f6347f617450f9c87347ff60d759464dd76328466e8b47490"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.16.1/fpt-linux-amd64"
      sha256 "4bcf8bc76364529fe36f70fa9f11e7e1a5868f5859079db7f3db71f822b0e349"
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
