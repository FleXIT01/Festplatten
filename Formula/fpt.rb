# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.10.0"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.0/fpt-macos-arm64"
      sha256 "f863dcdfeea9c5233a58b29724b8165da79a8e54847989200b3ae38ecb3add4c"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.0/fpt-macos-amd64"
      sha256 "bd7daebf60c1ee4a04440c61d09cd4bacf4647bfe66fff93bca58b0efb201085"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.0/fpt-linux-arm64"
      sha256 "f8eb6c2c1150f5b198712307a09190b8812e1e0689e56a69eb9a70873595d064"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.0/fpt-linux-amd64"
      sha256 "0abe935db8de7cec983acaf9e74da522790ed4ac454e5eb57236b3f1d77b7bb5"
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
