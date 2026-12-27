package com.limelight.preferences;

public final class ResolutionTest {
    public static void main(String[] args) {
        assert ResolutionDialog.dimension("320", 320) == 320;
        assert ResolutionDialog.dimension("240", 240) == 240;
        assert ResolutionDialog.dimension(" 2800 ", 320) == 2800;
        assert ResolutionDialog.dimension("1840", 240) == 1840;
        assert ResolutionDialog.dimension("4096", 320) == 4096;
        for (String value : new String[]{"", "abc", "-720", "239", "1081", "4098", "9999999999"}) {
            assert ResolutionDialog.dimension(value, 240) == 0 : value;
        }
        assert ResolutionDialog.dimension("318", 320) == 0;
        assert ResolutionDialog.dimension("318", 240) == 318;
        System.out.println("PASS keyboard and in-stream custom resolution bounds");
    }
}
