"""Regression coverage for the optional Ragas dependency (GHSA-rr9w-vmjp-9cg9)."""

import operator
import unittest


class PillowTests(unittest.TestCase):
    def test_signed_pixel_arithmetic(self):
        from PIL import Image, ImageMath

        for value, quotient, remainder in [(-12, 12, 0), (-(2**31), -(2**31), 0)]:
            image = Image.new("I", (1, 1), value)
            divisor = Image.new("I", (1, 1), -1)
            for op, expected in [(operator.truediv, quotient), (operator.mod, remainder)]:
                with self.subTest(value=value, op=op):
                    result = ImageMath.lambda_eval(
                        lambda args: op(args["image"], args["divisor"]),
                        image=image, divisor=divisor,
                    )
                    self.assertEqual(result.getpixel((0, 0)), expected)
