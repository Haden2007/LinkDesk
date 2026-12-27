package com.limelight.binding.input;

/** Converts high-resolution wheel steps into protocol units without losing fractional motion. */
public final class ScrollAxis {
    private double remainder;

    public short consume(float steps) {
        if (steps == 0 || Float.isNaN(steps) || Float.isInfinite(steps)) return 0;
        double units = steps * 120.0 + remainder;
        if (Math.abs(units) >= Short.MAX_VALUE) {
            remainder = 0;
            return units > 0 ? Short.MAX_VALUE : -Short.MAX_VALUE;
        }
        int output = (int) Math.copySign(Math.floor(Math.abs(units) + 0.5), units);
        remainder = units - output;
        return (short) output;
    }

    public void reset() {
        remainder = 0;
    }
}
