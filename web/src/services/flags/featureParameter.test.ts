import { describe, expect, it } from 'vitest';
import {
  readFeatureParameters,
  removeFeatureParameters,
} from './featureParameter';

describe('readFeatureParameters', () => {
  it.each([
    ['?feature.activity=on', true, ''],
    ['?feature.activity=off', false, ''],
    ['?feature.activity=on&ref=mail', true, '?ref=mail'],
    ['?ref=mail&feature.activity=off', false, '?ref=mail'],
    ['?a=1&feature.activity=on&b=2', true, '?a=1&b=2'],
    ['?session_token=a%2Bb&feature.activity=on', true, '?session_token=a%2Bb'],
    ['?q=a+b&x=%7e&feature.activity=on&empty&y=', true, '?q=a+b&x=%7e&empty&y='],
    ['?broken=%zz&feature.activity=on', true, '?broken=%zz'],
    ['?feature%2Eactivity=o%6E', true, ''],
    ['?feature.activity=on&feature.other=on', true, '?feature.other=on'],
    ['?b=2&feature.activity=on&a=1&b=1', true, '?b=2&a=1&b=1'],
  ])('applies %s', (search, value, expected) => {
    expect(readFeatureParameters(search)).toEqual({
      switches: { activity: value },
      search: expected,
    });
  });

  it.each([
    [''],
    ['?'],
    ['?ref=mail'],
    ['?feature.activity=yes'],
    ['?feature.activity=ON'],
    ['?feature.activity=1'],
    ['?feature.activity=true'],
    ['?feature.activity='],
    ['?feature.activity'],
    ['?feature.activity=on+'],
    ['?feature.activity=%6Fn%20'],
    ['?Feature.activity=on'],
    ['?feature.activity=on&feature.activity=off'],
    ['?feature.activity=on&feature.activity=on'],
    ['?feature.activity=on&feature%2Eactivity=yes'],
    ['?feature.other=on'],
    ['?feature.=on'],
    ['?feature.constructor=on'],
    ['?my.feature.activity=on'],
    ['??feature.activity=on'],
    ['?session_token=a%2Bb&feature.activity=yes&ref=mail'],
  ])('ignores %s and leaves the query as it is', (search) => {
    expect(readFeatureParameters(search)).toEqual({ switches: {}, search });
  });
});

describe('removeFeatureParameters', () => {
  it.each([
    ['', ''],
    ['?', '?'],
    ['?ref=mail', '?ref=mail'],
    ['?feature.activity=on', ''],
    ['?feature.activity=yes', ''],
    ['?feature.activity=on&feature.activity=off', ''],
    ['?feature.other=on&ref=mail', '?ref=mail'],
    ['?feature.=x&ref=mail', '?ref=mail'],
    ['?feature.activity&ref=mail', '?ref=mail'],
    ['?feature%2Eother=%3Cscript%3E&ref=mail', '?ref=mail'],
    ['?%66eature.activity=on&ref=mail', '?ref=mail'],
    [
      '?feature.activity=yes&session_token=a%2Bb&ref=mail&feature.other=on',
      '?session_token=a%2Bb&ref=mail',
    ],
    ['?my.feature.activity=on&q=a+b&x=%7e', '?my.feature.activity=on&q=a+b&x=%7e'],
    ['?ref=feature.activity', '?ref=feature.activity'],
  ])('turns %s into %s', (search, expected) => {
    expect(removeFeatureParameters(search)).toBe(expected);
  });
});
