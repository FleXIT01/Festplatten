# Homebrew-Formel für fpt – erzeugt von scripts/verteilen, nicht von Hand ändern.
#   brew tap flexit01/festplatten https://github.com/FleXIT01/Festplatten
#   brew install fpt
class Fpt < Formula
  desc "Securely wipe drives, recover data, back up, clone, partition and check drives"
  homepage "https://github.com/FleXIT01/Festplatten"
  version "2.11.2"
  license "Apache-2.0"

  on_macos do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.2/fpt-macos-arm64"
      sha256 "6b9c2f97e3da9c5026831e471d1c8668e2635c7614592ed7dd95d6e0de2f73c0"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.2/fpt-macos-amd64"
      sha256 "f1c791e47153b811ec29f644b9fa387443a6608d134e4dc130093cd0b9deb9a3"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.2/fpt-linux-arm64"
      sha256 "0fa281e6ebf92bc8c692386ce661f3bc1c2375e3ae4705dcfc0a7e016ff0e4b4"
    end
    on_intel do
      url "https://github.com/FleXIT01/Festplatten/releases/download/v2.11.2/fpt-linux-amd64"
      sha256 "cb8aecdbf155e125ee6f209e4e06c07161d8a7c3d6b2033e6059e2dd42ecd296"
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
