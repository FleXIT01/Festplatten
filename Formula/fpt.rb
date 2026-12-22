# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.10.1"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.1/fpt-macos-arm64"
      sha256 "ed529968bbb48862c652b3020e15781bb41a59592d4b4269a1076d9e9c7dd915"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.1/fpt-macos-amd64"
      sha256 "90daa93a15f9a9de0e05c69ebc92ebff2b2e208693acf2fd53065eaa4efa5e53"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.1/fpt-linux-arm64"
      sha256 "18088841bdd84959cdc7f9b9496d699447c20c8fc1533eb943332826cc3c2e69"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.10.1/fpt-linux-amd64"
      sha256 "ee334cdf95063920c0a02b092981f33263de5ec82876eb5e853a9b9f8574183a"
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
